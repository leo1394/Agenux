package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/consumerstats"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/scheduler"
    "agenux-cli/internal/session"
    "context"
    "crypto/cipher"
    "encoding/json"
    "time"
    "sync"
    "sync/atomic"
)

// MaxPending covers all admitted work, including suspended calls, so every
// accepted continuation has a place even during an ingress burst.
type Schedule struct{
    MaxPending,MaxPendingBytes,QueueSeconds int
    SuspendOnToolWait,Drain bool
    TenantWeights map[string]int
    Budget scheduler.Budget
}

type textJob struct{
    service *TextService
    manager session.Manager
    handle session.TextHandle
    ctx context.Context
    cancel context.CancelFunc
    page string
    partition string
    current func(context.Context)bool
    channel *hostChannel
    class scheduler.Class
    start time.Time
    message,grantRef,device string
    queued atomic.Bool
    requests,tokens int64
    exclusive *consumerstats.Meter
    unpin func()
    key cipher.AEAD
    checkpointBytes int
    epoch,written int
}

func(g *TextService)admit(m session.Manager,h session.TextHandle,row session.TextSession,count int,t session.TextTurn,current func(context.Context)bool,a ToolAccess,b *ToolBinding,page string)(string,error){
    tenant,app:=m.ConsumerPartition()
    if tenant==""||app==""||m.Owner()==""{return "",session.ErrNotFound}
    limits:=g.limits
    cfg:=limits.Scheduler
    if cfg.Drain{return "",session.ErrState}
    raw,_:=json.Marshal(b)
    size:=len(t.Input)+len(page)+len(raw)+len(t.Attachments)*64
    if g.pending>=cfg.MaxPending||size>cfg.MaxPendingBytes-g.pendingBytes{return "",session.ErrLimit}
    j:=&textJob{page:page,service:g,manager:m,handle:h,current:current,start:time.Now()}
    j.queued.Store(limits.HTTPSSlotMode==SlotMultiplexed)
    j.message,j.device=t.ID,a.Thumb
    if a.Grant!=""&&a.Thumb!=""{j.grantRef=grantReference(a.Grant)}
    j.class.Keys=[3]string{textDigest("tenant",tenant),textDigest("app",tenant,app),m.Owner()}
    j.class.Cost=1+size/8192
    j.class.TenantWeight=cfg.TenantWeights[tenant]
    caps:=limits.levels()
    day:=j.start.UTC().Format("2006-01-02")
    tx,err:=g.db.Begin();if err!=nil{return "",err}
    defer tx.Rollback()
    var valid bool
    if err=tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sessions WHERE sid=? AND owner=?
        AND (SELECT count(*) FROM messages WHERE sid=?)=?
        AND NOT EXISTS(SELECT 1 FROM tasks WHERE sid=?)
        AND NOT EXISTS(SELECT 1 FROM messages WHERE sid=? AND k=?))`,row.ID,m.Owner(),row.ID,count,row.ID,row.ID,t.Key).Scan(&valid);err!=nil{return "",err}
    if !valid{return "",session.ErrTextBusy}
    var future bool
    if err=tx.QueryRow("SELECT EXISTS(SELECT 1 FROM usage WHERE day>?)",day).Scan(&future);err!=nil||future{return "",session.ErrState}
    var charged []string
    for i,k:=range j.class.Keys{
        cap:=caps[i]
        j.class.Concurrent[i]=cap.MaxConcurrent
        if cap.MaxPending>0&&g.running[k]>=cap.MaxPending{return "",session.ErrLimit}
        if cap.DailyTurns==0&&cap.DailyBudgetMicros==0{continue}
        var n int64
        err=tx.QueryRow(`INSERT INTO usage VALUES(?,?,1) ON CONFLICT(day,partition)
            DO UPDATE SET turns=turns+1 RETURNING turns`,day,k).Scan(&n)
        if err!=nil{return "",err}
        if cap.DailyTurns>0&&n>cap.DailyTurns||cap.DailyBudgetMicros>0&&n>cap.DailyBudgetMicros/limits.TurnCostMicros{return "",session.ErrLimit}
        charged=append(charged,k)
    }
    if !j.fits(size){return "",session.ErrLimit}
    if err=insertMessage(tx,row.ID,t);err!=nil{return "",err}
    keys,_:=json.Marshal(charged)
    if _,err=tx.Exec("INSERT INTO tasks VALUES(?,?,'queued',0,?,?,?,NULL,NULL)",t.ID,row.ID,day,keys,j.start.Add(3*time.Minute).Unix());err!=nil{return "",err}
    // Exclusive admission is non-blocking. Never acknowledge a queued turn
    // when the operator requested a dedicated slot for its entire lifetime.
    var finish func(*consumerstats.Meter)
    if limits.HTTPSSlotMode==SlotExclusive{
        finish=g.pool.ReserveTurn(j.class)
        if finish==nil{return "",session.ErrLimit}
    }
    if err=tx.Commit();err!=nil{
        if finish!=nil{finish(nil)}
        return "",err
    }
    g.pending++
    j.charge(size)
    for _,k:=range j.class.Keys{g.running[k]++}
    ref:=textDigest(m.Owner(),row.ID,t.ID)
    j.ctx,j.cancel=context.WithCancel(g.ctx)
    j.partition=a.intentPartition()
    g.jobs[ref]=j
    if b!=nil{
        j.channel=&hostChannel{binding:*b,access:a,current:current,stopped:make(chan struct{}),intent:newTurnIntent(t,row.Turns),job:j}
        g.channels[ref]=j.channel
    }
    release:=func(){
        if finish!=nil{finish(j.exclusive)}
        j.cancel()
        delete(g.jobs,ref)
        g.pending--
        j.charge(-size-j.checkpointBytes)
        for _,k:=range j.class.Keys{
            g.running[k]--
            if g.running[k]==0{delete(g.running,k)}
        }
        if j.channel!=nil{j.channel.close();delete(g.channels,ref)}
    }
    // Do not retain the whole transcript or attachment bytes in the queue.
    stub:=session.TextSession{ID:row.ID,Agent:row.Agent,Model:row.Model,Turns:[]session.TextTurn{t}}
    g.wg.Add(1)
    go func(){defer g.wg.Done();g.run(j,stub,release)}()
    return t.ID,nil
}

func(j *textJob)Close(){if j.unpin!=nil{j.unpin()}}

func(j *textJob)beginStep(mid,from string)error{
    next:=j.epoch+1
    tx,err:=j.service.db.Begin();if err!=nil{return err}
    defer tx.Rollback()
    result,err:=tx.Exec("UPDATE tasks SET state='running',epoch=?,checkpoint=NULL,result=NULL WHERE mid=? AND state=? AND epoch=?",next,mid,from,j.epoch)
    if err!=nil{return err}
    if n,_:=result.RowsAffected();n!=1{return session.ErrState}
    if j.epoch==0&&j.grantRef!=""{
        now:=time.Now().Unix()
        if _,err=tx.Exec("DELETE FROM agent_usage WHERE seen<?",now-agentHistorySeconds);err!=nil{return err}
        if _,err=tx.Exec("INSERT OR REPLACE INTO agent_usage(ref,device,seen) VALUES(?,?,?)",j.grantRef,j.device,now);err!=nil{return err}
    }
    if err=tx.Commit();err!=nil{return err}
    if j.checkpointBytes!=0{
        j.service.mu.Lock()
        j.charge(-j.checkpointBytes)
        j.checkpointBytes=0
        j.service.mu.Unlock()
    }
    j.epoch=next
    return nil
}

func(j *textJob)Complete(ctx context.Context,stub *session.TextSession,bind func(string,string)error,emit func(string)error)error{
    g:=j.service
    if g.limits.HTTPSSlotMode==SlotExclusive{
        step,meter:=consumerstats.WithMeter(ctx,j.start)
        err:=j.execute(step,stub,bind,emit)
        if j.epoch>0{j.exclusive=meter}
        j.requests,j.tokens=meter.Requests.Load(),meter.Tokens.Load()
        return err
    }
    turn:=stub.Turns[0]
    deadline:=j.start.Add(time.Duration(g.limits.Scheduler.QueueSeconds)*time.Second)
    for{
        queued,cancel:=context.WithDeadline(ctx,deadline)
        step,meter:=consumerstats.WithMeter(ctx,j.start)
        j.queued.Store(true)
        release,err:=g.pool.Acquire(queued,j.class,j.epoch!=0,meter)
        cancel()
        if err!=nil{return err}
        j.queued.Store(false)
        err=j.execute(step,stub,bind,emit)
        j.requests+=meter.Requests.Load()
        j.tokens+=meter.Tokens.Load()
        release()
        if err!=adapter.ErrSuspended{return err}
        if err=j.wait(ctx,turn.ID);err!=nil{return err}
        deadline=time.Now().Add(time.Duration(g.limits.Scheduler.QueueSeconds)*time.Second)
    }
}

func(j *textJob)execute(ctx context.Context,stub *session.TextSession,bind func(string,string)error,emit func(string)error)error{
    g:=j.service
    if !j.current(ctx)||ctx.Err()!=nil||g.check(j.manager,identity.SendText)!=nil{return identity.ErrRevoked}
    row,err:=j.handle.Read();if err!=nil{return err}
    t:=stub.Turns[0]
    if len(row.Turns)==0||row.Turns[len(row.Turns)-1].ID!=t.ID{return session.ErrState}
    g.mu.Lock()
    files,err:=g.resolveFiles(j.manager,row.ID,t.Attachments)
    g.mu.Unlock()
    if err!=nil{return err}
    v,err:=g.broker.BeginInput(j.handle,row.ID,files);if err!=nil{return err}
    defer v.Close()
    if j.epoch!=0{if err=j.restore(t.ID);err!=nil{return err}}
    if h:=j.channel;h!=nil{
        binder,ok:=v.(interface{BindHostTools(adapter.HostTools)error})
        if !ok||binder.BindHostTools(h)!=nil{return identity.ErrUnsupported}
        if g.SuspendOnToolWait(){
            if step,ok:=v.(interface{Revision()string});ok&&step.Revision()!=""{
                if h.step==nil{
                    if pin,ok:=v.(interface{PinRevision()func()});ok{j.unpin=pin.PinRevision()}
                    h.step=&adapter.HostStep{Version:1,Agent:g.instance.agent.Type,Revision:step.Revision()}
                }
                if h.step.Revision!=step.Revision(){return session.ErrState}
            }else if h.step!=nil{return session.ErrState}
        }
    }
    from:="queued";if j.epoch!=0{from="ready"}
    if ctx.Err()!=nil{return ctx.Err()}
    if err=j.beginStep(t.ID,from);err!=nil{return err}
    return v.Complete(execution.WithAppContext(ctx,j.page),&row,func(agent,model string)error{
        if err:=bind(agent,model);err!=nil{return err}
        row.Agent,row.Model=agent,model
        return nil
    },emit)
}

// Subscribe before reading. Closing a shared signal cannot block a writer;
// slow readers always catch up from the ordered log.
type subscription struct{
    changed chan struct{}
    readers int
}
func(g *TextService)Watch(m session.Manager,id string)(<-chan struct{},func()){
    g.mu.Lock();defer g.mu.Unlock()
    h,err:=m.Text(g.root,id,identity.ReadSession)
    if err!=nil||g.db==nil||g.ctx.Err()!=nil{return nil,func(){}}
    path:=h.Key()
    s:=g.watchers[path]
    if s==nil{s=&subscription{changed:make(chan struct{})};g.watchers[path]=s}
    s.readers++
    return s.changed,sync.OnceFunc(func(){
        g.mu.Lock();defer g.mu.Unlock()
        s.readers--
        if s.readers==0&&g.watchers[path]==s{delete(g.watchers,path)}
    })
}
func(g *TextService)notify(path string){
    if s:=g.watchers[path];s!=nil{delete(g.watchers,path);close(s.changed)}
}

func(g *TextService)CancelMessage(m session.Manager,a ToolAccess,sid,mid string)error{
    g.mu.Lock();defer g.mu.Unlock()
    if err:=g.check(m,identity.SendText);err!=nil{return err}
    j:=g.jobs[textDigest(m.Owner(),sid,mid)]
    if j==nil||j.partition==""||j.partition!=a.intentPartition(){return session.ErrNotFound}
    j.cancel()
    if j.channel!=nil{j.channel.close()}
    return nil
}

// Capacity includes pending encrypted state until dispatch actually consumes
// it. Both admission and receipt processing hold the same service lock.
func(j *textJob)fits(size int)bool{
    g:=j.service
    if size>g.limits.Scheduler.MaxPendingBytes-g.pendingBytes{return false}
    for i,cap:=range g.limits.levels(){
        if cap.MaxPendingBytes>0&&size>cap.MaxPendingBytes-g.partitionBytes[j.class.Keys[i]]{return false}
    }
    return true
}
func(j *textJob)charge(size int){
    g:=j.service
    g.pendingBytes+=size
    for _,k:=range j.class.Keys{
        g.partitionBytes[k]+=size
        if g.partitionBytes[k]==0{delete(g.partitionBytes,k)}
    }
}
