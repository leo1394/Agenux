package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "context"
    "encoding/json"
    "io"
    "net/http"
    "net/http/httptest"
    "os"
    "strings"
    "sync"
    "sync/atomic"
    "testing"
    "time"
)

type multiplexBroker struct{
    hostBroker
    live,calls atomic.Int32
    block chan struct{}
    started chan struct{}
}
func(*multiplexBroker)Capacity()int{return 1}
func(b *multiplexBroker)BeginInput(h session.TextHandle,id string,_ []attachment.File)(execution.TextInvocation,error){
    if b.live.Add(1)!=1{panic("oversold worker")}
    return &multiplexInvocation{broker:b},nil
}
type multiplexInvocation struct{
    broker *multiplexBroker
    host adapter.HostTools
}
func(v *multiplexInvocation)Revision()string{return "v1"}
func(v *multiplexInvocation)Close(){v.broker.live.Add(-1)}
func(v *multiplexInvocation)BindHostTools(h adapter.HostTools)error{v.host=h;return nil}
func(v *multiplexInvocation)Complete(ctx context.Context,row *session.TextSession,bind func(string,string)error,emit func(string)error)error{
    if row.Agent==""{if err:=bind("codex","demo");err!=nil{return err}}
    t:=row.Turns[len(row.Turns)-1]
    if t.Input=="block"{
        close(v.broker.started)
        select{case <-ctx.Done():return ctx.Err();case <-v.broker.block:}
    }
    if v.host==nil{return emit(t.Input)}
    if len(row.Turns)!=1||t.Input!="alpha"||row.Model!=""&&row.Model!="demo"{return session.ErrState}
    w:=httptest.NewRecorder()
    req:=httptest.NewRequest("POST","/v1/responses",strings.NewReader(`{"model":"demo","stream":true}`))
    req.Header.Set("Authorization","Bearer ephemeral-secret")
    adapter.CodexHostGate(ctx,"demo",[]byte(`[{"role":"user","content":"alpha"}]`),v,v.host).ServeHTTP(w,req)
    if w.Code==503{return adapter.ErrSuspended}
    if w.Code!=200||!strings.Contains(w.Body.String(),"alpha-ok"){return adapter.ErrCodexText}
    return emit("alpha-ok")
}
func(v *multiplexInvocation)RoundTrip(req *http.Request)(*http.Response,error){
    raw,_:=io.ReadAll(req.Body)
    if strings.Contains(string(raw),"beta"){return nil,session.ErrState}
    item:=`{"type":"function_call","call_id":"one","name":"workspace_read","arguments":"{}"}`
    switch v.broker.calls.Add(1){
    case 1:
    case 2:
        if !strings.Contains(string(raw),"alpha-data")||!strings.Contains(string(raw),"function_call_output"){return nil,session.ErrState}
        item=`{"type":"message","content":[{"type":"output_text","text":"alpha-ok"}]}`
    default:return nil,session.ErrState
    }
    data:=`data: {"type":"response.completed","response":{"status":"completed","output":[`+item+`]}}`+"\n\n"
    return &http.Response{StatusCode:200,Header:http.Header{"Content-Type":{"text/event-stream"}},Body:io.NopCloser(strings.NewReader(data))},nil
}

func muxSubject(user string)session.Manager{
    s:=identity.ConsumerSubject("issuer","tenant","app",user,"resource","session:create session:read chat:send mcp:discover mcp:invoke workspace:read",time.Now().Add(time.Hour))
    anon:=true
    return session.Bind(s.WithClaimProof("client","key",&anon,time.Now().Unix()),identity.Consumer,"resource")
}
func muxOpen(t *testing.T,root string,b *multiplexBroker)*TextService{
    t.Helper()
    if err:=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
    g,err:=OpenTextService("resource",root,b,Limits{HTTPSSlotMode:SlotMultiplexed,Scheduler:&Schedule{MaxPending:2,MaxPendingBytes:4<<20,QueueSeconds:5,SuspendOnToolWait:true},Owner:Limit{DailyTurns:2}})
    if err!=nil{t.Fatal(err)}
    t.Cleanup(g.Close)
    return g
}
func muxEvents(t *testing.T,g *TextService,m session.Manager,id string)[]TextEvent{
    t.Helper()
    return muxEventsWithin(t,g,m,id,4*time.Second)
}
func muxEventsWithin(t *testing.T,g *TextService,m session.Manager,id string,timeout time.Duration)[]TextEvent{
    t.Helper()
    until:=time.After(timeout)
    for{
        changed,stop:=g.Watch(m,id)
        events,err:=g.Events(m,id,&TextCursor{})
        if err!=nil{t.Fatal(err)}
        if len(events)>0&&events[len(events)-1].Kind!="delta"{stop();return events}
        select{case <-changed:stop();case <-until:stop();t.Fatal("missing terminal event")}
    }
}
func muxCurrent(context.Context)bool{return true}

func TestMultiplexSuspendResume(t *testing.T){
    b:=&multiplexBroker{}
    g:=muxOpen(t,t.TempDir(),b)
    a,other:=muxSubject("a"),muxSubject("b")
    id,_:=g.Create(a)
    beta,_:=g.Create(other)
    access:=ToolAccess{Client:"client",Thumb:"thumb",Grant:"grant",Granted:[]string{"builtin/workspace_read"},Scopes:[]string{"mcp:discover","mcp:invoke","workspace:read"}}
    binding,_:=session.NewMessageID()
    tools:=&ToolBinding{ID:binding,Tools:[]adapter.HostTool{{Name:"workspace_read",Server:"builtin",Scope:"workspace:read",Schema:json.RawMessage(`{"type":"object"}`)}}}
    watch,stop:=g.Watch(a,id);defer stop()
    mid,err:=g.SubmitShared(a,id,"key",[]attachment.Part{{Type:"text",Text:"alpha"}},muxCurrent,access,tools)
    if err!=nil{t.Fatal(err)}
    for g.PendingTool(a,access,id,mid,binding)==""{
        select{case <-watch:case <-time.After(3*time.Second):t.Fatal("missing tool")}
        stop()
        watch,stop=g.Watch(a,id)
        events,_:=g.Events(a,id,&TextCursor{})
        if len(events)>0{t.Fatal(events)}
    }
    stop()
    if b.live.Load()!=0{t.Fatal("sandbox remained live")}
    status,err:=g.AgentStatus(context.Background(),[]string{grantReference(access.Grant)})
    if err!=nil||status.Free!=1||status.Waiting!=1||status.Queued!=0||len(status.Used)!=1||status.Tasks[0].State!="waiting"{t.Fatal("suspended slot",status,err)}
    if _,err=g.Submit(other,beta,"key","beta",muxCurrent);err!=nil{t.Fatal(err)}
    if events:=muxEvents(t,g,other,beta);len(events)!=2||events[0].Text!="beta"{t.Fatal(events)}
    if _,err=g.Events(other,id,&TextCursor{});err!=session.ErrNotFound{t.Fatal("owner leak",err)}
    call:=g.PendingTool(a,access,id,mid,binding)
    action:=func(kind,ticket string,result *ToolReply)(any,error){return g.ToolAction(a,access,id,mid,binding,call,kind,ticket,result)}
    claim,err:=action("claim","",nil);if err!=nil{t.Fatal(err)}
    ticket:=claim.(ToolClaim).Ticket
    again,err:=action("claim","",nil);if err!=nil||again.(ToolClaim).Ticket!=ticket{t.Fatal("claim changed")}
    answer:=&ToolReply{Text:"alpha-data"}
    if _,err=action("result","wrong",answer);err==nil{t.Fatal("wrong ticket")}
    if _,err=action("result",ticket,answer);err!=nil{t.Fatal(err)}
    events:=muxEvents(t,g,a,id)
    if len(events)!=2||events[0].Text!="alpha-ok"||b.calls.Load()!=2{t.Fatal(events,b.calls.Load())}
    if _,err=action("result",ticket,answer);err!=nil{t.Fatal(err)}
    if _,err=action("result",ticket,&ToolReply{});err!=session.ErrTextBusy{t.Fatal("conflicting duplicate",err)}
    fromCall,err:=g.Events(a,id,&TextCursor{Last:call})
    if err!=nil||len(fromCall)!=2||fromCall[0].Text!="alpha-ok"{t.Fatal(fromCall,err)}
    rest,err:=g.Events(a,id,&TextCursor{Last:events[0].Cursor})
    if err!=nil||len(rest)!=1||rest[0].Kind!="done"{t.Fatal(rest,err)}
}

func TestMultiplexReceiptBoundary(t *testing.T){
    root:=t.TempDir()
    b:=&multiplexBroker{}
    m:=muxSubject("receipt")
    access:=ToolAccess{Client:"client",Thumb:"thumb",Grant:"grant",Granted:[]string{"builtin/workspace_read"},Scopes:[]string{"mcp:discover","mcp:invoke","workspace:read"}}
    binding,_:=session.NewMessageID()
    tools:=&ToolBinding{ID:binding,Tools:[]adapter.HostTool{{Name:"workspace_read",Server:"builtin",Scope:"workspace:read",Schema:json.RawMessage(`{"type":"object"}`)}}}
    answer:=&ToolReply{Text:"alpha-data"}
    var id,mid,call,ticket string
    // Subtest cleanup closes the database before the next service opens it.
    if !t.Run("pending",func(t *testing.T){
        g:=muxOpen(t,root,b)
        var err error
        id,err=g.Create(m);if err!=nil{t.Fatal(err)}
        mid,err=g.SubmitShared(m,id,"key",[]attachment.Part{{Type:"text",Text:"alpha"}},muxCurrent,access,tools)
        if err!=nil{t.Fatal(err)}
        until:=time.After(4*time.Second)
        for call==""{
            changed,stop:=g.Watch(m,id)
            call=g.PendingTool(m,access,id,mid,binding)
            if call==""{select{case <-changed:case <-until:stop();t.Fatal("missing claim")}}
            stop()
        }
        claim,err:=g.ToolAction(m,access,id,mid,binding,call,"claim","",nil)
        if err!=nil{t.Fatal(err)}
        ticket=claim.(ToolClaim).Ticket
        // Exercise the pending ticket boundary without waiting 100 seconds.
        expiry:=func(at int64){
            g.mu.Lock();defer g.mu.Unlock()
            h:=g.hostChannel(m,access,id,mid,binding)
            if h==nil{t.Fatal("channel closed")}
            h.mu.Lock();defer h.mu.Unlock()
            h.pending.claim.Expires=at
        }
        expiry(time.Now().Unix())
        if g.PendingTool(m,access,id,mid,binding)!=""{t.Fatal("expired call visible")}
        if _,err=g.ToolAction(m,access,id,mid,binding,call,"claim","",nil);err!=session.ErrNotFound{t.Fatal("expired claim",err)}
        if _,err=g.ToolAction(m,access,id,mid,binding,call,"result",ticket,answer);err!=session.ErrNotFound{t.Fatal("expired result",err)}
        expiry(claim.(ToolClaim).Expires)
        if _,err=g.ToolAction(m,access,id,mid,binding,call,"result",ticket,answer);err!=nil{t.Fatal(err)}
        if events:=muxEvents(t,g,m,id);len(events)!=2||events[1].Kind!="done"{t.Fatal(events)}
    }){return}
    t.Run("reopened",func(t *testing.T){
        g:=muxOpen(t,root,b)
        submit:=func(a ToolAccess,key,proof string,reply *ToolReply)error{
            _,err:=g.ToolAction(m,a,id,mid,key,call,"result",proof,reply)
            return err
        }
        if err:=submit(access,binding,ticket,answer);err!=nil{t.Fatal(err)}
        if err:=submit(access,binding,ticket,&ToolReply{Text:"changed"});err!=session.ErrTextBusy{t.Fatal("changed body",err)}
        other:=access;other.Thumb="other"
        if submit(other,binding,ticket,answer)==nil||submit(access,"other",ticket,answer)==nil||submit(access,binding,"other",answer)==nil{t.Fatal("receipt binding lost")}
        if b.calls.Load()!=2{t.Fatal("duplicate execution")}
    })
}

func TestMultiplexAdmission(t *testing.T){
    b:=&multiplexBroker{block:make(chan struct{}),started:make(chan struct{})}
    g:=muxOpen(t,t.TempDir(),b)
    m:=muxSubject("owner")
    id,_:=g.Create(m)
    var wg sync.WaitGroup
    ids:=make(chan string,20)
    for range cap(ids){
        wg.Add(1)
        go func(){
            defer wg.Done()
            mid,err:=g.Submit(m,id,"k","block",muxCurrent)
            if err!=nil{t.Error(err)}
            ids<-mid
        }()
    }
    wg.Wait();close(ids)
    first:=<-ids
    for mid:=range ids{if mid!=first{t.Fatal("duplicate message")}}
    select{case <-b.started:case <-time.After(3*time.Second):t.Fatal("missing worker")}
    if _,err:=g.Submit(m,id,"next","next",muxCurrent);err!=session.ErrTextBusy{t.Fatal(err)}
    second,_:=g.Create(m)
    if _,err:=g.Submit(m,second,"k","second",muxCurrent);err!=nil{t.Fatal(err)}
    other:=muxSubject("other")
    third,_:=g.Create(other)
    if _,err:=g.Submit(other,third,"k","third",muxCurrent);err!=session.ErrLimit{t.Fatal("unbounded",err)}
    close(b.block)
    muxEvents(t,g,m,id)
    muxEvents(t,g,m,second)
    if _,err:=g.Submit(m,id,"next","next",muxCurrent);err!=session.ErrLimit{t.Fatal("daily limit",err)}
}

func TestFreshConsumerDoesNotImportJSON(t *testing.T){
    root:=t.TempDir()
    m:=muxSubject("owner")
    if err:=os.Mkdir(root+"/"+m.Owner(),0700);err!=nil{t.Fatal(err)}
    id,_:=m.NewID()
    path:=root+"/"+m.Owner()+"/"+id+".json"
    if err:=os.WriteFile(path,[]byte(`{"ID":"`+id+`"}`),0600);err!=nil{t.Fatal(err)}
    if err:=os.WriteFile(root+"/usage.json",[]byte("unused"),0600);err!=nil{t.Fatal(err)}
    g:=muxOpen(t,root,&multiplexBroker{})
    if ids,err:=g.List(m);err!=nil||len(ids)!=0{t.Fatal("unexpected import",err)}
    if _,err:=g.Events(m,id,&TextCursor{});err==nil{t.Fatal("read stale JSON")}
    if _,err:=os.Stat(path);err!=nil{t.Fatal("changed old state",err)}
}

func TestMultiplexCrashRecovery(t *testing.T){
    root:=t.TempDir()
    b:=&multiplexBroker{}
    open:=func()*TextService{
        g,err:=OpenTextService("resource",root,b,Limits{HTTPSSlotMode:SlotMultiplexed,Scheduler:&Schedule{MaxPending:8,MaxPendingBytes:1<<20,QueueSeconds:2}})
        if err!=nil{t.Fatal(err)}
        return g
    }
    if err:=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
    g:=open()
    m:=muxSubject("recover")
    cases:=map[string]string{}
    for _,state:=range []string{"queued","running","waiting","ready"}{
        id,err:=g.Create(m);if err!=nil{t.Fatal(err)}
        cases[state]=id
        mid,_:=session.NewMessageID()
        tx,err:=g.db.Begin();if err!=nil{t.Fatal(err)}
        if err=insertMessage(tx,id,session.TextTurn{Key:"key",ID:mid,Input:state,Status:"running"});err!=nil{t.Fatal(err)}
        if _,err=tx.Exec("INSERT INTO tasks VALUES(?,?,?,1,'day',?,1,NULL,NULL)",mid,id,state,[]byte(`["tenant"]`));err!=nil{t.Fatal(err)}
        if err=tx.Commit();err!=nil{t.Fatal(err)}
        stale:=session.TextSession{ID:id,Turns:[]session.TextTurn{{ID:mid,Status:"done"}}}
        if err=g.saveStep(stale,&textJob{});err==nil{t.Fatal("stale worker committed")}
    }
    if _,err:=g.db.Exec("INSERT INTO usage VALUES('day','tenant',4)");err!=nil{t.Fatal(err)}
    g.Close()
    g=open();defer g.Close()
    for state,id:=range cases{
        events:=muxEvents(t,g,m,id)
        if len(events)!=1||events[0].Kind!="error"||strings.Contains(events[0].Text,"unknown_outcome")!=(state=="waiting"){t.Fatal(state,events)}
        if mid,err:=g.Submit(m,id,"key",state,muxCurrent);err!=nil||mid!=events[0].Message{t.Fatal(state,mid,err)}
    }
    var n int
    if err:=g.db.QueryRow("SELECT turns FROM usage WHERE partition='tenant'").Scan(&n);err!=nil||n!=3{t.Fatal("incorrect refund",err,n)}
}

func TestMultiplexRevokedAndRollback(t *testing.T){
    b:=&multiplexBroker{}
    g:=muxOpen(t,t.TempDir(),b)
    m:=muxSubject("revoked")
    id,_:=g.Create(m)
    if _,err:=g.db.Exec("CREATE TRIGGER fail_admit BEFORE INSERT ON tasks BEGIN SELECT RAISE(ABORT,'fault'); END");err!=nil{t.Fatal(err)}
    if _,err:=g.Submit(m,id,"key","test",muxCurrent);err==nil{t.Fatal("accepted partial transaction")}
    var n int
    if err:=g.db.QueryRow("SELECT (SELECT count(*) FROM usage)+(SELECT count(*) FROM messages)").Scan(&n);err!=nil||n!=0{t.Fatal("partial commit",n,err)}
    if _,err:=g.db.Exec("DROP TRIGGER fail_admit");err!=nil{t.Fatal(err)}
    if _,err:=g.Submit(m,id,"key","block",func(context.Context)bool{return false});err!=nil{t.Fatal(err)}
    if events:=muxEvents(t,g,m,id);len(events)!=1||events[0].Kind!="error"{t.Fatal(events)}
    if err:=g.db.QueryRow("SELECT sum(turns) FROM usage").Scan(&n);err!=nil||n!=0{t.Fatal("reservation retained",n,err)}
}

func TestMultiplexCancelQueued(t *testing.T){
    b:=&multiplexBroker{block:make(chan struct{}),started:make(chan struct{})}
    g:=muxOpen(t,t.TempDir(),b)
    m:=muxSubject("owner")
    first,_:=g.Create(m)
    second,_:=g.Create(m)
    if _,err:=g.Submit(m,first,"k","block",muxCurrent);err!=nil{t.Fatal(err)}
    select{case <-b.started:case <-time.After(3*time.Second):t.Fatal("no worker")}
    a:=ToolAccess{Client:"client",Thumb:"thumb",Grant:"grant"}
    mid,err:=g.SubmitShared(m,second,"k",[]attachment.Part{{Type:"text",Text:"cancel"}},muxCurrent,a,nil)
    if err!=nil{t.Fatal(err)}
    wrong:=a;wrong.Thumb="different"
    if err=g.CancelMessage(m,wrong,second,mid);err==nil{t.Fatal("foreign device cancelled")}
    if err=g.CancelMessage(m,a,second,mid);err!=nil{t.Fatal(err)}
    if got:=muxEvents(t,g,m,second);len(got)!=1||got[0].Kind!="error"{t.Fatal(got)}
    close(b.block)
    muxEvents(t,g,m,first)
    if _,err=g.Submit(m,second,"next","retry",muxCurrent);err!=nil{t.Fatal(err)}
    muxEvents(t,g,m,second)
}

func TestMultiplexIsolationAndFanout(t *testing.T){
    root:=t.TempDir()
    if err:=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
    g,err:=OpenTextService("resource",root,&multiplexBroker{},Limits{HTTPSSlotMode:SlotMultiplexed,Scheduler:&Schedule{MaxPending:128,MaxPendingBytes:2<<20,QueueSeconds:30}})
    if err!=nil{t.Fatal(err)}
    defer g.Close()
    type client struct{subject session.Manager;id,marker string}
    users:=make([]client,100)
    for i:=range users{
        marker,_:=session.NewMessageID()
        m:=muxSubject(marker)
        id,err:=g.Create(m);if err!=nil{t.Fatal(err)}
        users[i]=client{m,id,marker}
    }
    // A deliberately unread fan-out must not stall the single worker.
    var signals []<-chan struct{}
    for range 10000{
        changed,stop:=g.Watch(users[0].subject,users[0].id)
        defer stop()
        signals=append(signals,changed)
    }
    for _,u:=range users{
        if _,err:=g.Submit(u.subject,u.id,"same-key",u.marker,muxCurrent);err!=nil{t.Fatal(err)}
    }
    for i,u:=range users{
        events:=muxEvents(t,g,u.subject,u.id)
        if len(events)!=2||events[0].Text!=u.marker||events[1].Kind!="done"{t.Fatal("incorrect output",i)}
        other:=users[(i+1)%len(users)]
        if _,err:=g.Events(other.subject,u.id,&TextCursor{});err!=session.ErrNotFound{t.Fatal("foreign events",i)}
    }
    for _,ch:=range signals{select{case <-ch:default:t.Fatal("missed notification")}}
}

func TestMultiplexQueueTimeout(t *testing.T){
    b:=&multiplexBroker{block:make(chan struct{}),started:make(chan struct{})}
    g:=muxOpen(t,t.TempDir(),b)
    g.limits.Scheduler.QueueSeconds=1
    m:=muxSubject("expiry")
    first,_:=g.Create(m)
    second,_:=g.Create(m)
    if _,err:=g.Submit(m,first,"key","block",muxCurrent);err!=nil{t.Fatal(err)}
    select{case <-b.started:case <-time.After(3*time.Second):t.Fatal("missing worker")}
    if _,err:=g.Submit(m,second,"key","expired",muxCurrent);err!=nil{t.Fatal(err)}
    got:=muxEvents(t,g,m,second)
    if len(got)!=1||got[0].Kind!="error"||!strings.Contains(got[0].Text,"timeout"){t.Fatal(got)}
    close(b.block)
    muxEvents(t,g,m,first)
    if _,err:=g.Submit(m,second,"next","retry",muxCurrent);err!=nil{t.Fatal(err)}
    muxEvents(t,g,m,second)
}
