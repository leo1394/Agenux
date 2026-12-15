package process

import (
    "agenux-cli/internal/platform"
    "agenux-cli/internal/adapter"
    "context"
    "os"
    "os/exec"
    "path/filepath"
    "syscall"
    "time"
)

func RunThread(parent context.Context,plan adapter.Plan,cred *syscall.Credential)(string,error){
    return ExchangeThread(parent,plan,cred,false)
}
func ExchangeThread(parent context.Context,plan adapter.Plan,cred *syscall.Credential,resume bool)(string,error){
    return ThreadProcess(parent,plan,cred,resume,nil)
}
func ThreadProcess(parent context.Context,plan adapter.Plan,cred *syscall.Credential,resume bool,selection *adapter.CodexSelection)(string,error){
    if cred==nil&&os.Geteuid()==0||cred!=nil&&cred.Uid==0||len(plan.Environment)==0{return "",platform.ErrIsolation}
    cwd,err:=filepath.EvalSymlinks(plan.Directory);if err!=nil{return "",platform.ErrIsolation}
    ctx,cancel:=context.WithTimeout(parent,8*time.Second);defer cancel()
    cmd:=exec.CommandContext(ctx,plan.Executable,adapter.CodexServerArgs()...)
    cmd.Dir=cwd;cmd.Env=plan.Environment
    cmd.SysProcAttr=&syscall.SysProcAttr{Credential:cred,Setpgid:true}
    cmd.Cancel=func()error{return syscall.Kill(-cmd.Process.Pid,syscall.SIGKILL)}
    in,err:=cmd.StdinPipe();if err!=nil{return "",platform.ErrIsolation};defer in.Close()
    out,err:=cmd.StdoutPipe();if err!=nil{return "",platform.ErrIsolation};defer out.Close()
    if err=cmd.Start();err!=nil{return "",platform.ErrIsolation}
    // Close our pipe on timeout even if a descendant kept the writer open.
    stop:=context.AfterFunc(ctx,func(){out.Close()});defer stop()
    id,err:=adapter.ExchangeThread(in,out,cwd,plan,resume,selection)
    in.Close()
    if err!=nil{cancel()}
    if wait:=cmd.Wait();err!=nil||wait!=nil{return "",adapter.ErrNative}
    return id,nil
}

