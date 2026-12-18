package core

import (
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "context"
    "fmt"
    "os"
    "slices"
    "sync"
    "sync/atomic"
    "testing"
    "time"
)

// Synthetic work with real admission, scheduler, session isolation and WAL.
// These timings include admission and queueing, not network or model latency.
type baselineBroker struct{
    hostBroker
    capacity int
    live,peak atomic.Int32
    results sync.Map
}
type sample struct{
    entered,first time.Time
    id string
}
func(b *baselineBroker)Capacity()int{return b.capacity}
func(b *baselineBroker)BeginInput(h session.TextHandle,id string,_ []attachment.File)(execution.TextInvocation,error){
    n:=b.live.Add(1)
    if int(n)>b.capacity{panic("oversold capacity")}
    for old:=b.peak.Load();n>old&&!b.peak.CompareAndSwap(old,n);old=b.peak.Load(){}
    return &baselineStep{b,sample{id:id,entered:time.Now()}},nil
}
type baselineStep struct{
    b *baselineBroker
    s sample
}
func(v *baselineStep)Close(){v.b.live.Add(-1)}
func(v *baselineStep)Complete(ctx context.Context,row *session.TextSession,bind func(string,string)error,emit func(string)error)error{
    if row.Agent==""{if err:=bind("codex","fixture");err!=nil{return err}}
    select{case <-ctx.Done():return ctx.Err();case <-time.After(5*time.Millisecond):}
    v.s.first=time.Now()
    v.b.results.Store(v.s.id,v.s)
    return emit(row.Turns[len(row.Turns)-1].Input)
}

func baselineOpen(t *testing.T,b *baselineBroker,mode SlotMode,limit int)(*TextService,string){
    t.Helper()
    root:=t.TempDir()
    if err:=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
    g,err:=OpenTextService("resource",root,b,Limits{HTTPSSlotMode:mode,Scheduler:&Schedule{MaxPending:limit,MaxPendingBytes:128<<20,QueueSeconds:30}})
    if err!=nil{t.Fatal(err)}
    t.Cleanup(g.Close)
    return g,root
}
func TestBuilderBursts(t *testing.T){
    if os.Getenv("AGENUX_TEST_BURSTS")!="1"{t.Skip("explicit burst test")}
    for _,slots:=range []int{1,2,4,8,16,32}{
        for _,n:=range []int{100,500,1000}{
            for _,mode:=range []SlotMode{SlotExclusive,SlotMultiplexed}{
                t.Run(fmt.Sprintf("%s-%d-%d",mode,slots,n),func(t *testing.T){
                    b:=&baselineBroker{capacity:slots}
                    g,_:=baselineOpen(t,b,mode,64)
                    m:=muxSubject("burst")
                    ids:=make([]string,n)
                    for i:=range ids{
                        id,err:=g.Create(m);if err!=nil{t.Fatal(err)}
                        ids[i]=id
                    }
                    start:=make(chan struct{})
                    var wg sync.WaitGroup
                    sent:=make([]time.Time,n)
                    errs:=make([]error,n)
                    for i,id:=range ids{
                        wg.Add(1)
                        go func(){
                            defer wg.Done()
                            <-start
                            sent[i]=time.Now()
                            _,errs[i]=g.Submit(m,id,"key",id,muxCurrent)
                        }()
                    }
                    begin:=time.Now()
                    close(start);wg.Wait()
                    var queue,first []int64
                    for i,id:=range ids{
                        if errs[i]==session.ErrLimit{continue}
                        if errs[i]!=nil{t.Fatal(errs[i])}
                        events:=muxEventsWithin(t,g,m,id,32*time.Second)
                        if len(events)!=2||events[0].Text!=id||events[1].Kind!="done"{t.Fatal("missing or mixed events")}
                        value,_:=b.results.Load(id)
                        step:=value.(sample)
                        queue=append(queue,step.entered.Sub(sent[i]).Microseconds())
                        first=append(first,step.first.Sub(sent[i]).Microseconds())
                    }
                    if len(first)==0||b.live.Load()!=0{t.Fatal("no completion or slot leak")}
                    var rows int
                    if err:=g.db.QueryRow("SELECT count(*) FROM messages").Scan(&rows);err!=nil||rows!=len(first){t.Fatal("message count",rows,err)}
                    pct:=func(a []int64)string{
                        slices.Sort(a)
                        return fmt.Sprintf("%d/%d/%d",a[(len(a)*50-1)/100],a[(len(a)*95-1)/100],a[(len(a)*99-1)/100])
                    }
                    t.Logf("mode=%s slots=%d burst=%d ok=%d busy=%d peak=%d start_us=%s first_us=%s total_ms=%d",mode,slots,n,len(first),n-len(first),b.peak.Load(),pct(queue),pct(first),time.Since(begin).Milliseconds())
                })
            }
        }
    }
}

func TestBuilderTenantProgress(t *testing.T){
    if os.Getenv("AGENUX_TEST_BURSTS")!="1"{t.Skip("explicit load test")}
    b:=&baselineBroker{capacity:1}
    g,_:=baselineOpen(t,b,SlotMultiplexed,320)
    big:=muxSubject("large")
    subject:=identity.ConsumerSubject("issuer","small","other","small","resource","session:create session:read chat:send",time.Now().Add(time.Hour))
    anon:=true
    small:=session.Bind(subject.WithClaimProof("client","device",&anon,time.Now().Unix()),identity.Consumer,"resource")
    for round:=range 5{
        var ids []string
        for range 200{
            id,err:=g.Create(big);if err!=nil{t.Fatal(err)}
            ids=append(ids,id)
        }
        sid,err:=g.Create(small);if err!=nil{t.Fatal(err)}
        for _,id:=range ids{
            if _,err=g.Submit(big,id,"large",id,muxCurrent);err!=nil{t.Fatal(err)}
        }
        if _,err=g.Submit(small,sid,"small","small",muxCurrent);err!=nil{t.Fatal(err)}
        if ev:=muxEvents(t,g,small,sid);len(ev)!=2||ev[0].Text!="small"{t.Fatal("small tenant starvation")}
        var pending int
        if err=g.db.QueryRow("SELECT count(*) FROM tasks").Scan(&pending);err!=nil||pending==0{t.Fatal("small tenant drained last",err)}
        t.Logf("round=%d other tenant tasks remaining=%d",round,pending)
        for _,id:=range ids{
            ev:=muxEvents(t,g,big,id)
            if len(ev)!=2||ev[0].Text!=id{t.Fatal("bad owner data")}
        }
    }
}

// Sustained two-slot, multi-user WAL check. Refresh synthetic identities
// every round and retain the same database for the entire observation.
func TestBuilderSoak(t *testing.T){
    raw:=os.Getenv("AGENUX_TEST_SOAK")
    if raw==""{t.Skip("explicit timed test")}
    length,err:=time.ParseDuration(raw)
    if err!=nil||length<time.Second||length>24*time.Hour{t.Fatal("invalid soak duration")}
    b:=&baselineBroker{capacity:2}
    g,root:=baselineOpen(t,b,SlotMultiplexed,64)
    start:=time.Now()
    tick:=time.NewTicker(15*time.Second);defer tick.Stop()
    finish:=time.NewTimer(length);defer finish.Stop()
    submitted:=0
    check:=func(){
        var live,rows int
        var integrity string
        if err:=g.db.QueryRow("SELECT (SELECT count(*) FROM tasks),(SELECT count(*) FROM messages)").Scan(&live,&rows);err!=nil||live!=0||submitted!=rows||b.live.Load()!=0{t.Fatal("retained jobs or lost messages",live,rows,submitted,err)}
        if err:=g.db.QueryRow("PRAGMA quick_check").Scan(&integrity);err!=nil||integrity!="ok"{t.Fatal("integrity",err)}
        wal,err:=os.Stat(root+"/consumer.sqlite-wal");if err!=nil{t.Fatal(err)}
        fd,err:=os.ReadDir("/proc/self/fd");if err!=nil{t.Fatal(err)}
        fmt.Printf("elapsed=%s completed=%d tasks=%d fd=%d wal_bytes=%d integrity=ok\n",time.Since(start).Round(time.Second),submitted,live,len(fd),wal.Size())
    }
    for round:=0;;round++{
        ids:=make([]string,4)
        for i:=range ids{
            m:=muxSubject(fmt.Sprintf("soak-%d-%d",round/100,i))
            id,err:=g.Create(m);if err!=nil{t.Fatal(err)}
            ids[i]=id
            first,err:=g.Submit(m,id,"once",id,muxCurrent);if err!=nil{t.Fatal(err)}
            if again,err:=g.Submit(m,id,"once",id,muxCurrent);err!=nil||again!=first{t.Fatal("idempotency failed",err)}
            submitted++
        }
        for i,id:=range ids{
            m:=muxSubject(fmt.Sprintf("soak-%d-%d",round/100,i))
            ev:=muxEvents(t,g,m,id)
            if len(ev)!=2||ev[0].Text!=id||ev[1].Kind!="done"{t.Fatal("bad receipt")}
            b.results.Delete(id)
        }
        if round%60==0{check()}
        select{case <-tick.C:case <-finish.C:check();return}
    }
}
