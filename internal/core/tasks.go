package core

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/task"
    "agenux-cli/internal/execution"
    "context"
    "path/filepath"
    "encoding/json"
)

// Candidate-only wiring. Do not advertise delegatedTasks until fixed isolated
// executors, artifacts, usage and A2A conformance are complete.
func (s *Server) wireTasks(profiles []string)error{
    s.mu.Lock();defer s.mu.Unlock()
    if s.closed||s.peers.Count()!=0||s.tasks!=nil{return ErrConfig}
    ledger,err:=task.New(s.state,s.config.InstanceID,profiles);if err!=nil{return err};ledger.BuildVersion=s.config.BuildVersion;s.tasks=ledger;return nil
}
func (s *Server) taskCall(auth *identity.Connection,method string,p map[string]json.RawMessage)(any,error){
    owner,err:=s.authorize(auth,identity.ManageGrants);if err!=nil{return nil,err}
    if s.taskWorkerDone!=nil{select{case <-s.taskWorkerDone:return nil,errBusy;default:}}
    switch method{
    case "grant.create":
        ttl,slots:=3600,1
        if raw:=p["ttlSeconds"];len(raw)>0{if string(raw)=="null"||json.Unmarshal(raw,&ttl)!=nil{return nil,task.ErrRequest}}
        if raw:=p["maxConcurrent"];len(raw)>0{if string(raw)=="null"||json.Unmarshal(raw,&slots)!=nil{return nil,task.ErrRequest}}
        issued,err:=s.tasks.Create(owner,stringParam(p,"actorId"),stringParam(p,"profile"),ttl,slots);if err!=nil{return nil,err}
        return map[string]any{"grantId":issued.GrantID,"credential":issued.Credential,"actorId":issued.ActorID,"principalId":issued.PrincipalID,"instanceId":issued.InstanceID,"profile":issued.Profile,"expiresAt":issued.ExpiresAt,"maxConcurrent":issued.MaxConcurrent},nil
    case "grant.revoke":
        id:=stringParam(p,"grantId");if err=s.tasks.Revoke(owner,id);err!=nil{return nil,err};s.revokeNative(id);return map[string]any{"grantId":id,"revoked":true},nil
    case "tasks.get":return s.tasks.View(owner,stringParam(p,"taskId"))
    case "tasks.list":rows,err:=s.tasks.List(owner);return map[string]any{"tasks":rows},err
    case "delegated.call":
        params:=map[string]json.RawMessage{};if raw:=p["params"];len(raw)>0{if json.Unmarshal(raw,&params)!=nil||params==nil{return nil,task.ErrRequest}}
        return s.tasks.DelegatedContext(auth.Context(),owner,stringParam(p,"grantId"),stringParam(p,"credential"),stringParam(p,"method"),params)
    };return nil,errUnsupported
}

// Candidate-only production-shaped wiring: all executable selection stays in
// the root policy. The core owns worker cancellation before closing its store.
func (s *Server) wireIsolatedTasks(profiles []task.Profile,socket string)error{return s.wireIsolatedTaskConfig(profiles,socket,nil)}
func (s *Server) wireIsolatedTaskConfig(profiles []task.Profile,socket string,endpoints map[string]string)error{
    if !filepath.IsAbs(socket)||filepath.Clean(socket)!=socket{return ErrConfig}
    s.mu.Lock();defer s.mu.Unlock()
    if s.closed||s.peers.Count()!=0||s.tasks!=nil{return ErrConfig}
    ledger,err:=task.NewConfigured(s.state,s.config.InstanceID,profiles,endpoints);if err!=nil{return err}
    ledger.BuildVersion=s.config.BuildVersion
    if err=ledger.RecoverInterrupted();err!=nil{return err}
    executors:=map[string]task.Executor{};for _,profile:=range profiles{
        if !profile.Native{executors[profile.Name]=execution.IsolatedTaskExecutor(socket,profile.Name)}
    }
    if len(executors)==0{s.tasks=ledger;return nil}
    worker,err:=task.NewRecoveredWorker(ledger,executors);if err!=nil{return err}
    ctx,cancel:=context.WithCancel(context.Background());s.tasks=ledger;s.taskWorkerCancel=cancel;s.taskWorkerDone=make(chan struct{})
    go func(){
        defer close(s.taskWorkerDone)
        if len(endpoints)==0{s.taskWorkerErr=worker.Run(ctx);return}
        results:=make(chan error,2);go func(){results<-worker.Run(ctx)}();go func(){results<-ledger.RunPush(ctx)}()
        first:=<-results;cancel();second:=<-results;if first!=nil{s.taskWorkerErr=first}else{s.taskWorkerErr=second}
    }();return nil
}
