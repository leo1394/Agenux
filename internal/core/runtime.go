package core

import (
    "agenux-cli/internal/task"
    "context"
    "net"
    "sync"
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
    server,err:=OpenCandidate(config.Core);if err!=nil{return nil,err}
    if err=server.wireExecutionProfiles(config.Profiles,config.BrokerSocket,config.RunRoot);err!=nil{server.Close();return nil,err}
    if len(config.Tasks)>0{if err=server.wireIsolatedTasks(config.Tasks,config.BrokerSocket);err!=nil{server.Close();return nil,err}}
    return server,nil
}
func(s *Server)ServeListener(ctx context.Context,listener *net.UnixListener)error{
    if ctx==nil||listener==nil{return ErrConfig}
    ctx,cancel:=context.WithCancel(ctx)
    var peers sync.WaitGroup
    defer func(){cancel();listener.Close();peers.Wait()}()
    done:=make(chan struct{});defer close(done)
    go func(){select{case <-ctx.Done():listener.Close();case <-done:}}()
    slots:=make(chan struct{},128)
    for{
        peer,err:=listener.AcceptUnix();if err!=nil{if ctx.Err()!=nil{return nil};return err}
        select{case slots<-struct{}{}:peers.Add(1);go func(){defer peers.Done();defer func(){<-slots}();_=s.ServeConnection(ctx,peer)}();default:peer.Close()}
    }
}
