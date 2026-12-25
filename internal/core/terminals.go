package core

import (
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "agenux-cli/internal/terminal"
    "context"
    "crypto/rand"
    "encoding/hex"
    "encoding/json"
    "errors"
    "sync"
    "time"
)

// This candidate registry has no public launcher/configuration route. The
// production route remains disabled until an isolated adapter is implemented.
type terminalRegistry struct {
    mu sync.Mutex
    recovery map[string]ownerRecovery
    exclusive map[string]string
    jobs map[string]*execution.Managed
    turns map[string]*rpcTurn
    launch func(context.Context,identity.Principal,string,int,int,string)(*execution.Managed,error)
}
type terminalPeer struct {
    calls *clientCalls
    id string
    current string
    catalog string
    job *execution.Managed
    cancel context.CancelFunc
    done chan struct{}
    notify func(string,any)error
}
func newTerminalPeer(notify func(string,any)error)(*terminalPeer,error){
    var id [16]byte;if _,err:=rand.Read(id[:]);err!=nil{return nil,err}
    return &terminalPeer{id:hex.EncodeToString(id[:]),notify:notify},nil
}
func (p *terminalPeer) detach(){
    if p.calls!=nil{p.calls.bind(nil)}
    if p.cancel!=nil{p.cancel();<-p.done;p.cancel=nil}
    if p.job!=nil{p.job.Detach(p.id);p.job=nil}
}
func (p *terminalPeer) stream(ctx context.Context,job *execution.Managed,q *execution.EventStream,sid string){
    if p.calls!=nil{p.calls.bind(job)}
    ctx,p.cancel=context.WithCancel(ctx);p.done=make(chan struct{});p.job=job
    go func(){defer close(p.done);for{
        e,ok:=q.Next(ctx);if !ok{return}
        params:=map[string]any{"sessionId":sid,"runId":e.RunID}
        method:=""
        switch e.Kind{
        case "changed":method="terminal.changed";params["attachmentId"]=p.id;params["seq"]=e.LastSeq
        case "output":method="terminal.data";params["seq"]=e.Frame.Seq;params["data"]=e.Frame.Data;params["cols"]=e.Frame.Cols;params["rows"]=e.Frame.Rows
        case "ready":method="terminal.ready"
        case "control":method="terminal.control.changed";params["epoch"]=e.Epoch;params["controllerAttachmentId"]=e.ControllerAttachmentID;if e.ControllerAttachmentID==""{params["controllerAttachmentId"]=nil};role:="view";if e.ControllerAttachmentID==p.id{role="control"};params["role"]=role;params["attachmentId"]=p.id
        case "exit":method="terminal.exit";params["code"]=e.ExitCode;params["reason"]=e.ExitReason;params["lastSeq"]=e.LastSeq
        }
        if method!=""{if p.notify(method,params)!=nil{return}}
    }}()
}
var errTerminalParams=execution.ErrParameters
var errBusy=errors.New("Session busy")
func decodeParams(p map[string]json.RawMessage,target any)error{
    data,err:=json.Marshal(p);if err!=nil{return errTerminalParams}
    // Null is not a numeric/boolean value; distinguish absent optional fields.
    for _,key:=range []string{"cols","rows","afterSeq","epoch","expectedEpoch","takeover","mode","viewportVersion","before","limit"}{if string(p[key])=="null"{return errTerminalParams}}
    if json.Unmarshal(data,target)!=nil{return errTerminalParams};return nil
}
func (s *Server) terminalCall(auth *identity.Connection,peer *terminalPeer,method string,p map[string]json.RawMessage)(any,error){
    principal,err:=s.authorize(auth,identity.NativeAccess);if err!=nil{return nil,err}
    sid:=stringParam(p,"sessionId")
    if _,err=s.sessions.Find(principal,sid);err!=nil{return nil,err}
    r:=s.terminals;if r==nil{return nil,errUnsupported}
    r.mu.Lock();defer r.mu.Unlock()
    if _,err=s.sessions.Find(principal,sid);err!=nil{return nil,err}
    key:=principal.ID+":"+sid
    job:=r.jobs[key]
    owner:=r.exclusive[key];observer:=owner!=""&&owner!=peer.id
    if observer{
        switch method{case "terminal.open","terminal.detach","terminal.read","terminal.snapshot","terminal.scrollback":default:return nil,errExclusive}
    }
    if method=="session.stop"{
        if turn:=r.turns[key];turn!=nil{turn.cancel();r.mu.Unlock();select{case <-turn.done:case <-time.After(5*time.Second):r.mu.Lock();return nil,errBusy};r.mu.Lock()}
        if job!=nil{ctx,cancel:=context.WithTimeout(context.Background(),2*time.Second);defer cancel();job.Shutdown(ctx);select{case <-job.Done():case <-time.After(5*time.Second):return nil,errBusy}}
        return map[string]any{},nil
    }
    if sid!=peer.current{return nil,session.ErrNotFound}
    if method=="terminal.open"{
        if r.turns[key]!=nil{return nil,errBusy}
        if _,err=s.sessions.Usable(principal,sid);err!=nil{return nil,err}
        var params terminal.OpenParams;if err=decodeParams(p,&params);err!=nil{return nil,err}
        if params.ViewportVersion<0||params.ViewportVersion>1||params.ViewportVersion==1&&(params.Mode==nil||params.AfterSeq!=0){return nil,errTerminalParams}
        if observer{
            if job==nil||job.Snapshot().Finished{return nil,errExclusive}
            if params.Mode==nil{return nil,errExclusive}
            if *params.Mode!="view"&&*params.Mode!="control"{return nil,terminal.ErrMode}
            view:="view";params.Mode=&view
        }
        if peer.job!=nil{if peer.job.Snapshot().Finished{peer.detach()}else{return nil,errBusy}}
        if job==nil||job.Snapshot().Finished{
            if params.AfterSeq>0{return nil,terminal.ErrRun}
            if params.Cols<1||params.Cols>4096||params.Rows<1||params.Rows>4096{return nil,terminal.ErrDimensions}
            if params.Mode!=nil&&*params.Mode!="control"&&*params.Mode!="view"{return nil,terminal.ErrMode}
            if !s.canStartLocked(){return nil,errBusy}
            if len(r.jobs)>=32&&job==nil{return nil,terminal.ErrLimit}
            if !s.tryNativeSlot(){return nil,errBusy}
            job,err=r.launch(s.operationContext(auth),principal,sid,params.Cols,params.Rows,peer.catalog)
            if err!=nil{s.releaseNativeSlot();return nil,err}
            r.jobs[key]=job
            if s.nativeSlots!=nil{
                go func(done <-chan struct{}){<-done;s.releaseNativeSlot()}(job.Done())
            }
        }
        result,q,err:=job.Attach(peer.id,peer.catalog,params);if err!=nil{return nil,err}
        result.ObserveOnly=observer;peer.stream(s.operationContext(auth),job,q,sid);return result,nil
    }
    if job==nil||peer.job!=job||!job.Attached(peer.id)||stringParam(p,"attachmentId")!=peer.id{return nil,session.ErrNotFound}
    var control terminal.ControlParams;if err=decodeParams(p,&control);err!=nil{return nil,err}
    switch method{
    case "terminal.detach":peer.detach();return map[string]any{},nil
    case "terminal.control.acquire":return job.Acquire(peer.id,control)
    case "terminal.control.release":return job.Release(peer.id,control)
    case "terminal.input":var data string;if len(p["data"])==0||string(p["data"])=="null"||json.Unmarshal(p["data"],&data)!=nil{return nil,errTerminalParams};return map[string]any{},job.Input(peer.id,control,data)
    case "terminal.resize":var size struct{Cols,Rows int};if err=decodeParams(p,&size);err!=nil{return nil,err};return map[string]any{},job.Resize(peer.id,control,size.Cols,size.Rows)
    case "terminal.snapshot":
        var q struct{AfterSeq *uint64;RunID string}
        if err=decodeParams(p,&q);err!=nil{return nil,err}
        r.mu.Unlock();defer r.mu.Lock()
        return job.Screen(peer.id,q.RunID,q.AfterSeq)
    case "terminal.scrollback":
        var q struct{Before *uint64;Limit int;RunID string}
        if err=decodeParams(p,&q);err!=nil{return nil,err}
        r.mu.Unlock();defer r.mu.Lock()
        return job.Scrollback(peer.id,q.RunID,q.Before,q.Limit)
    case "terminal.read":var cursor struct{AfterSeq uint64};if err=decodeParams(p,&cursor);err!=nil{return nil,err};return job.Read(cursor.AfterSeq)
    }
    return nil,errUnsupported
}

func (s *Server) deleteTerminalSession(auth *identity.Connection,sid string)error{
    principal,err:=s.authorize(auth,identity.NativeAccess);if err!=nil{return err}
    if _,err=s.sessions.Find(principal,sid);err!=nil{return err}
    r:=s.terminals;r.mu.Lock();defer r.mu.Unlock();key:=principal.ID+":"+sid
    if r.turns[key]!=nil{return errBusy}
    if job:=r.jobs[key];job!=nil{
        if !job.Snapshot().Finished{return errBusy}
    }
    if err=s.sessions.Delete(principal,sid);err!=nil{return err}
    delete(r.jobs,key)
    return nil
}
