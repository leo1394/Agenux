package process

import (
    "agenux-cli/internal/adapter"
    "context"
    "fmt"
    "syscall"
)

// Verify an existing vendor conversation using the candidate binary in an
// isolated probe directory. No production session or model request is used.
func ProbeUpgrade(ctx context.Context,def adapter.Definition,directory string,cred *syscall.Credential,active,entry string)error{
    plan:=adapter.Plan{Executable:active,Directory:directory,Environment:[]string{"HOME="+directory,"PATH=/usr/bin:/bin"}}
    if def.Protocol()==adapter.ThreadProtocol{
        plan.Environment=append(plan.Environment,def.ConfigKey+"="+directory)
        plan.Session="runtime-probe"
        id,err:=RunThread(ctx,plan,cred);if err!=nil{return err}
        plan.NativeID=id;plan.Executable=entry
        _,err=ExchangeThread(ctx,plan,cred,true)
        return err
    }
    if def.Protocol()!=adapter.SessionAPI{return ErrPlan}
    plan.Environment=append(plan.Environment,"OPENCODE_DISABLE_AUTOUPDATE=true")
    session,err:=CreateOpenCode(ctx,plan,cred)
    if err!=nil{return fmt.Errorf("create baseline OpenCode session: %w",err)}
    plan.Executable=entry
    return WithOpenCode(ctx,plan,cred,func(ctx context.Context,address,password string)error{
        _,err:=adapter.NewOpenCodeAPI(address,password,plan.Directory).History(ctx,session,nil)
        return err
    })
}
