package supervisor

import (
    "context"
    "errors"
    "os/exec"
    "syscall"
)

type process struct{command *exec.Cmd;done chan struct{}}
func(p *process)Done()<-chan struct{}{return p.done}
func(p *process)Terminate()error{return p.command.Process.Signal(syscall.SIGTERM)}
func(p *process)Kill()error{return p.command.Process.Kill()}
// StartCommand accepts a prevalidated deployment command, never public RPC input.
// The installer supplies credentials/environment. Cancellation is handled by Run,
// preserving TERM -> deadline -> KILL -> Wait instead of immediate context KILL.
func StartCommand(ctx context.Context,command *exec.Cmd)(Child,error){
    if err:=ctx.Err();err!=nil{return nil,err}
    if command==nil||command.Path==""||command.Process!=nil{return nil,errors.New("invalid child command")}
    if err:=command.Start();err!=nil{return nil,err}
    child:=&process{command:command,done:make(chan struct{})}
    go func(){_=command.Wait();close(child.done)}()
    return child,nil
}
