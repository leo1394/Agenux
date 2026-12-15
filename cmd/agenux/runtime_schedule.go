package main

import (
    agentruntime "agenux-cli/internal/runtime"
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/deployment"
    "agenux-cli/internal/execution"
    "context"
    "log"
    "os"
    "path/filepath"
    "time"
)

// Only a live production supervisor owns a timer. Network I/O and candidate
// probes run off the readiness/ACL refresh path, one at a time per instance.
type runtimeSchedule struct{
    check func(context.Context,string,candidateDeployment)error
    agentruntime.Schedule
}
func(s *runtimeSchedule)stop(){s.Stop()}

func(s *runtimeSchedule)tick(ctx context.Context,now time.Time,path string,c candidateDeployment){
    if c.Scope!="production"{return}
    check:=s.check;if check==nil{check=updateAdmittedRuntime}
    s.Tick(ctx,now,func()bool{
        _,err:=os.Lstat(filepath.Join(filepath.Dir(path),"admission.json"))
        return err==nil
    },func(work context.Context){
        if err:=check(work,path,c);err!=nil&&ctx.Err()==nil{
            log.Printf("event=runtime-upgrade-failed instance=%s agent=%s error=%T",c.Core.InstanceName,c.Core.AgentType,err)
        }
    })
}

func updateAdmittedRuntime(ctx context.Context,path string,c candidateDeployment)error{
    ok,err:=deployment.AdmissionReady(path,c.Binary,c.Core.InstanceName)
    if err!=nil||!ok{return err}
    policy,err:=execution.LoadIsolatedPolicy(c.Policy);if err!=nil{return err}
    _,_,_,profiles,err:=policy.DeploymentProfiles();if err!=nil{return err}
    if err=verifyProductionPins(c,profiles);err!=nil{return err}
    r,err:=policy.ManagedRuntime(c.Core.AgentType);if err!=nil{return err}
    if adapter.Lookup(c.Core.AgentType).UsesBridge(){
        file:=filepath.Join(filepath.Dir(c.Binary),"..","libexec","agenux","requirements.txt")
        if _,e:=os.Stat(file);!os.IsNotExist(e){
            requested,e:=requestedVersion(file,"",adapter.Lookup(c.Core.AgentType).Package.Requirement);if e!=nil||requested!="latest"{return e}
        }
    }
    return r.AutoUpgrade(ctx)
}
