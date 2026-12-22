package main

import (
    security "agenux-cli/consumersecurity"
    consumerhttp "agenux-cli/internal/transport/https"
    "agenux-cli/internal/core"
    "agenux-cli/internal/execution"
    "errors"
    "os"
    "path/filepath"
    "syscall"
)

type workerSettings struct{
    RouterEnabled *bool
    StateDir string
    Runtime execution.TextRuntime
    MaxConcurrent int
    Limits core.Limits
}

type consumerConfig struct{
    security.Service
    consumerhttp.Config
    workerSettings
}

func(c *consumerConfig)checkRouter()error{
    if c.RouterEnabled==nil||*c.RouterEnabled{
        if c.Route==nil{return errors.New("consumer router enabled: configure Route or set RouterEnabled=false for direct serving")}
        if c.Service!=(security.Service{})||!c.Config.WorkerOnly(){return errors.New("routed Consumer cannot configure the HTTPS gateway or Console")}
        if err:=consumerhttp.ValidateServiceTags(c.Route.Tags);err!=nil{return err}
        if c.Limits.HTTPSSlotMode==""{c.Limits.HTTPSSlotMode=core.SlotMultiplexed}
    }else if c.Route!=nil{return errors.New("RouterEnabled=false conflicts with Route")}
    if c.Limits.HTTPSSlotMode==""{c.Limits.HTTPSSlotMode=core.SlotExclusive}
    return nil
}

func serveConsumer(path string)error{
    var c consumerConfig
    if err:=security.ReadConfig(path,&c);err!=nil{return err}
    return runConsumer(c,"",nil)
}

func runConsumer(c consumerConfig,expectedInstance string,ready func()error)error{
    if err:=c.checkRouter();err!=nil{return err}
    if c.Route==nil{
        if _,err:=os.Lstat(filepath.Join(c.StateDir,"consumer-route.json"));!os.IsNotExist(err){return core.ErrConfig}
    }else{
        if err:=checkPoolState(c.StateDir);err!=nil{return err}
        if allocation:=c.Route.Allocation;allocation!=nil{
            actual:=consumerhttp.Allocation{MaxConcurrent:c.MaxConcurrent,WarmWorkers:c.Runtime.WarmWorkers}
            if s:=c.Limits.Scheduler;s!=nil{
                actual.MemoryMiB=int64(s.Budget.MemoryMiB)
                actual.RPM,actual.TPM=s.Budget.RPM,s.Budget.TPM
            }
            if actual!=*allocation{return core.ErrConfig}
        }
    }
    // This dedicated server owns the process. SQLite may recreate its WAL
    // sidecars after a checkpoint, so keep them private for its lifetime.
    syscall.Umask(0077)
    resource:=c.Audience
    if c.Route!=nil{resource=consumerhttp.PoolIdentity(c.Route.Directory)}
    broker,err:=execution.NewTextBroker(resource,c.StateDir,c.Runtime,c.MaxConcurrent)
    if err!=nil{return err}
    defer broker.Close()
    if expectedInstance!=""{
        if _,id,_:=broker.Binding();id!=expectedInstance{return core.ErrConfig}
    }
    service,err:=core.OpenTextService(resource,c.StateDir,broker,c.Limits)
    if err!=nil{return err}
    defer service.Close()
    if c.Route!=nil{
        return consumerhttp.ServeRouted(c.Config,service,ready)
    }
    handler,err:=consumerhttp.Handler(c.Config,c.Origin,service)
    if err!=nil{return err}
    status,err:=consumerhttp.DirectStatus(c.Config,service)
    if err!=nil{return err}
    if status!=nil{defer status.Close()}
    return c.Serve(handler)
}

func serveConsumerRouter(path string)error{
    var c struct{
        security.Service
        consumerhttp.RouterConfig
    }
    if err:=security.ReadConfig(path,&c);err!=nil{return err}
    syscall.Umask(0077)
    gatewayDefaults(&c.Service,&c.Config,filepath.Dir(path))
    handler,err:=consumerhttp.NewRouter(c.RouterConfig,c.Origin)
    if err!=nil{return err}
    defer handler.Close()
    return c.Serve(handler)
}
