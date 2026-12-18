package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/task"
    "context"
    "encoding/json"
    "time"
)

// Only a bound, live native delegation can submit against its own session.
// A PTY task is a controller-managed work item. Never type arbitrary text
// into a terminal or infer completion from prompts or screen contents.
func(s *Server)nativeTaskCall(auth *identity.Connection,peer *terminalPeer,method string,p map[string]json.RawMessage)(any,error){
    owner,err:=s.authorize(auth,identity.NativeAccess);if err!=nil{return nil,err}
    g:=s.grant
    id:=stringParam(p,"taskId")
    read:=func()(any,error){_,view,err:=g.ledger.NativeTask(g.NativeGrant,id);return view,err}
    if method=="tasks.get"{if len(p)!=1{return nil,task.ErrRequest};return read()}
    if method!="tasks.submit"&&method!="tasks.complete"{return nil,errUnsupported}
    sid,run:=stringParam(p,"sessionId"),stringParam(p,"runId")
    if sid==""||sid!=peer.current||run==""&&p["runId"]!=nil{return nil,task.ErrRequest}
    r:=s.terminals
    r.mu.Lock();defer r.mu.Unlock()
    if g.ctx.Err()!=nil{return nil,task.ErrDenied}
    if _,err=s.sessions.Usable(owner,sid);err!=nil{return nil,err}
    key:=owner.ID+":"+sid
    if holder:=r.exclusive[key];holder!=""&&holder!=peer.id{return nil,errExclusive}
    job:=r.jobs[key]
    if run!=""{
        if job==nil||peer.job!=job||r.exclusive[key]!=peer.id{return nil,errExclusive}
        snapshot:=job.Snapshot()
        if snapshot.RunID!=run||snapshot.Finished||snapshot.Controller!=peer.id{return nil,errExclusive}
    }
    if method=="tasks.complete"{
        var artifact *string
        if run==""||len(p)!=4||json.Unmarshal(p["artifact"],&artifact)!=nil||artifact==nil{return nil,task.ErrRequest}
        t,_,err:=g.ledger.NativeTask(g.NativeGrant,id);if err!=nil{return nil,err}
        if t.NativeSession!=sid||t.NativeRun!=run{return nil,task.ErrDenied}
        if t.State=="completed"&&t.Artifact==*artifact{return read()}
        if err=g.ledger.Finish(id,t.AttemptID,*artifact,"","unknown");err!=nil{return nil,err}
        return read()
    }
    for k:=range p{switch k{case "sessionId","runId","idempotencyKey","text","dispatchContext":default:return nil,task.ErrRequest}}
    dispatch,err:=task.ParseDispatch(p["dispatchContext"]);if err!=nil{return nil,err}
    text:=stringParam(p,"text")
    req:=adapter.TurnRequest{Text:text,Catalog:"[]"}
    if run==""&&s.nativeTurn==nil{return nil,errUnsupported}
    if adapter.ValidateTurn(&req)!=nil{return nil,task.ErrRequest}
    available:=run!=""||r.turns[key]==nil&&(job==nil||job.Snapshot().Finished)&&s.canStartLocked()
    reserved:=run==""&&available&&s.tryNativeSlot()
    if run==""{available=reserved}
    t,created,err:=g.ledger.BeginNative(g.NativeGrant,sid,run,stringParam(p,"idempotencyKey"),text,dispatch,available)
    if reserved&&(err!=nil||!created){s.releaseNativeSlot()}
    if err!=nil{return nil,err}
    id=t.ID
    if !created{return read()}
    // watchGrant cancels under the same registry lock before waiting.
    s.wg.Add(1)
    if run!=""{
        go func(){defer s.wg.Done();s.watchTerminalTask(t,job)}()
    }else{
        ctx,cancel:=context.WithCancel(g.route.Context(g.ctx))
        turn:=&rpcTurn{sid:sid,cancel:cancel,done:make(chan struct{})}
        if r.turns==nil{r.turns=map[string]*rpcTurn{}}
        r.turns[key]=turn
        go func(){
            defer s.wg.Done()
            defer s.releaseNativeSlot()
            defer func(){cancel();r.mu.Lock();delete(r.turns,key);close(turn.done);r.mu.Unlock()}()
            err:=g.ledger.RunNative(ctx,g.NativeGrant,t.ID,func(ctx context.Context,in task.Input)(task.Outcome,error){
                if ctx.Err()!=nil{return task.Outcome{},ctx.Err()}
                result,err:=s.nativeTurn(ctx,owner,sid,req,func(context.Context,execution.ToolRequest)(execution.ToolResult,error){
                    return execution.ToolResult{},errUnsupported
                },func(string,string)error{return ctx.Err()})
                if err==nil&&len(result.Usage)>0&&string(result.Usage)!="null"{err=in.ObserveUsage(result.Usage)}
                return task.Outcome{Artifact:result.Text,SideEffect:"unknown"},err
            })
            if err!=nil{g.ledger.Finish(t.ID,t.AttemptID,"","WORKER_INTERRUPTED","unknown")}
        }()
    }
    return read()
}

func(s *Server)watchTerminalTask(t task.Task,job *execution.Managed){
    g:=s.grant
    ticker:=time.NewTicker(250*time.Millisecond);defer ticker.Stop()
    for{
        select{
        case <-g.ctx.Done():
        case <-job.Done():
        case <-ticker.C:
            current,_,err:=g.ledger.NativeTask(g.NativeGrant,t.ID)
            if err==nil&&current.State=="completed"{return}
            if err==nil&&current.State=="working"{continue}
            ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second)
            job.Shutdown(ctx);cancel()
        }
        g.ledger.Finish(t.ID,t.AttemptID,"","WORKER_INTERRUPTED","unknown")
        return
    }
}
