package core

import (
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/task"
    "context"
    "time"
)

// A native grant owns a view of the same instance. Its repository partition,
// broker identity and terminal registry are distinct from the SSH user's.
type nativeBindings struct{
    socket,root string
    profiles map[string]execution.IsolatedProfile
    views map[string]*Server
}
type nativeSession struct{
    task.NativeGrant
    uid uint32
    route execution.NativeRoute
    ledger *task.Ledger
    ctx context.Context
    cancel context.CancelFunc
}

func(s *Server)operationContext(auth *identity.Connection)context.Context{
    if s.grant!=nil{return s.grant.route.Context(auth.Context())}
    return auth.Context()
}

func(g *nativeSession)authorize(cfg Config,p identity.Principal,action identity.Action)(identity.Principal,error){
    if p.ID!=g.Owner||g.ctx.Err()!=nil||g.ledger.CheckNative(g.NativeGrant)!=nil{return identity.Principal{},identity.ErrRevoked}
    subject:=identity.NativeDelegation(cfg.InstanceID,p,g.ID,time.UnixMilli(g.Expires))
    instance,err:=ResolveInstance(identity.Delegated,cfg.InstanceID,cfg.AgentType)
    if err!=nil{return identity.Principal{},err}
    if _,err=instance.Sessions(subject,action);err!=nil{return identity.Principal{},err}
    return identity.Principal{ID:g.ID,UID:g.uid,Username:"delegated"},nil
}

func(s *Server)bindNative(p identity.Principal,id,credential string)(*Server,error){
    if s.bindings==nil||s.tasks==nil{return nil,errUnsupported}
    grant,err:=s.tasks.BindNative(p,id,credential);if err!=nil{return nil,err}
    s.mu.Lock();defer s.mu.Unlock()
    if s.closed{return nil,ErrClosed}
    b:=s.bindings
    if existing:=b.views[id];existing!=nil{
        if existing.grant.NativeGrant!=grant||existing.grant.ctx.Err()!=nil{return nil,task.ErrDenied}
        return existing,nil
    }
    if len(b.views)>=128{return nil,task.ErrLimit}
    if _,collision:=b.profiles[id];collision{return nil,task.ErrDenied}
    route:=execution.NativeRoute{Owner:p.ID,Grant:id,Profile:grant.Profile}
    worker,err:=b.profiles[p.ID].DelegatedProfile(route);if err!=nil{return nil,err}
    view:=&Server{config:s.config,nativeSlots:s.nativeSlots,state:s.state,sessions:s.sessions,toolClients:map[string]*clientCalls{}}
    profiles:=map[string]ExecutionProfile{id:{UID:worker.UID,Native:worker.Native,History:worker.History,External:worker.External}}
    if err=view.wireExecutionProfiles(profiles,b.socket,b.root);err!=nil{return nil,err}
    ctx,cancel:=context.WithDeadline(context.Background(),time.UnixMilli(grant.Expires))
    view.grant=&nativeSession{grant,worker.UID,route,s.tasks,ctx,cancel}
    b.views[id]=view
    s.wg.Add(1)
    go s.watchGrant(view,p)
    return view,nil
}

// Disconnect keeps an exclusive run recoverable. Expiry, revocation, policy
// failure and service shutdown cancel all connections and jobs for this grant.
func(s *Server)watchGrant(view *Server,owner identity.Principal){
    defer s.wg.Done()
    g:=view.grant
    ticker:=time.NewTicker(time.Second);defer ticker.Stop()
    for g.ctx.Err()==nil{
        select{
        case <-g.ctx.Done():
        case <-ticker.C:
            accounts,err:=identity.ReadPrincipals(s.mapping)
            if err!=nil||accounts[owner.UID]!=owner||!identity.SystemAccess(owner)||g.ledger.CheckNative(g.NativeGrant)!=nil{g.cancel()}
        }
    }
    r:=view.terminals
    r.mu.Lock()
    for _,turn:=range r.turns{turn.cancel()}
    jobs:=make([]*execution.Managed,0,len(r.jobs))
    for _,job:=range r.jobs{jobs=append(jobs,job)}
    r.mu.Unlock()
    ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
    for _,job:=range jobs{job.Shutdown(ctx)}
    view.wg.Wait()
    s.mu.Lock();delete(s.bindings.views,g.ID);s.mu.Unlock()
}

func(s *Server)revokeNative(id string){
    if s.bindings==nil{return}
    s.mu.Lock();defer s.mu.Unlock()
    if v:=s.bindings.views[id];v!=nil{v.grant.cancel()}
}

// Caller holds the terminal registry lock. Reattaching does not consume a slot.
func(s *Server)canStartLocked()bool{
    if s.grant==nil{return true}
    if s.grant.ctx.Err()!=nil{return false}
    count:=len(s.terminals.turns)
    for _,job:=range s.terminals.jobs{if !job.Snapshot().Finished{count++}}
    return count<s.grant.Slots
}
