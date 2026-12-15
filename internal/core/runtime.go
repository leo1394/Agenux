package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/task"
    "context"
    "net"
    "agenux-cli/internal/transport/a2x"
)

// Runtime is a deployment-owned candidate configuration, not an RPC payload.
// Production feature advertisement remains gated independently.
type Runtime struct{
    Core Config
    BrokerSocket string
    RunRoot string
    Profiles map[string]ExecutionProfile
    Tasks []task.Profile
}
func OpenRuntimeCandidate(config Runtime)(*Server,error){
    if len(config.Tasks)>0&&!adapter.Lookup(config.Core.AgentType).Tasks{return nil,ErrConfig}
    server,err:=OpenCandidate(config.Core);if err!=nil{return nil,err}
    if err=server.wireExecutionProfiles(config.Profiles,config.BrokerSocket,config.RunRoot);err!=nil{server.Close();return nil,err}
    for _,contract:=range config.Tasks{
        if !contract.Native{continue}
        if server.bindings==nil{
            server.bindings=&nativeBindings{socket:config.BrokerSocket,root:config.RunRoot,profiles:map[string]execution.IsolatedProfile{},views:map[string]*Server{}}
        }
        for id,profile:=range config.Profiles{
            if profile.TaskExecutor==nil||profile.TaskExecutor.UID==profile.UID||profile.TaskExecutor.UID==0{server.Close();return nil,ErrConfig}
            worker:=server.bindings.profiles[id]
            worker.Principal,worker.UID,worker.Native,worker.TaskExecutor=id,profile.UID,profile.Native,profile.TaskExecutor
            worker.Tasks=append(worker.Tasks,execution.FixedTaskProfile{Name:contract.Name,Protocol:"native"})
            server.bindings.profiles[id]=worker
        }
    }
    if len(config.Tasks)>0{if err=server.wireIsolatedTasks(config.Tasks,config.BrokerSocket);err!=nil{server.Close();return nil,err}}
    return server,nil
}
func(s *Server)ServeListener(ctx context.Context,listener *net.UnixListener)error{
    if ctx==nil||listener==nil{return ErrConfig}
    return a2x.Listen(ctx,listener,s.ServeConnection)
}
