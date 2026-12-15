package execution

import (
    "agenux-cli/internal/adapter"
    "context"
    "io"
    "os/exec"
    "time"
)

// A single prompt owns the child. RPC waits for further commands after the
// final event, so it must be stopped explicitly and reaped before release.
func runApplication(ctx context.Context,cancel context.CancelFunc,cmd *exec.Cmd,d adapter.Definition,plan adapter.TextLaunch,emit func(string)error)error{
    cmd.WaitDelay=time.Second
    stdout,err:=cmd.StdoutPipe();if err!=nil{return err}
    var input io.WriteCloser
    if plan.RPC{
        input,err=cmd.StdinPipe();if err!=nil{return err}
    }else{cmd.Stdin=plan.Stdin}
    if err=cmd.Start();err!=nil{return err}
    var written chan error
    if plan.RPC{
        written=make(chan error,1)
        go func(){
            _,e:=io.Copy(input,plan.Stdin)
            if e!=nil{cancel()}
            written<-e
        }()
    }
    // Single-answer CLIs can print a diagnostic and then exit nonzero.
    // Publish their answer only after the process has completed successfully.
    var reply string
    sink:=emit
    if d.Text==adapter.TextHeadless{sink=func(text string)error{reply=text;return nil}}
    err=d.ReadApplicationEvents(stdout,plan.RPC,sink)
    if err==nil{err=ctx.Err()}
    if err!=nil||plan.RPC{cancel()}
    wait:=cmd.Wait()
    if plan.RPC{
        if e:=<-written;err==nil{err=e}
        return err
    }
    if err!=nil{return err}
    if wait!=nil{return wait}
    if err=ctx.Err();err!=nil{return err}
    if d.Text==adapter.TextHeadless{return emit(reply)}
    return nil
}
