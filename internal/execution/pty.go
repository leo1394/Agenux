//go:build darwin || linux

// Package execution contains candidate execution primitives. LocalPTY is an
// explicit same-UID prototype, not the isolated Agent launcher required by P3.
package execution

import (
    "agenux-cli/internal/execution/process"
    "context"
    "errors"
    "io"
    "os"
    "os/exec"
    "path/filepath"
    "sync"
    "syscall"
    "time"

    "github.com/creack/pty"
)

var ErrPlan=process.ErrPlan
var ErrClosed=errors.New("PTY closed")

type LocalPTY struct {
    command *exec.Cmd
    control *os.File
    stream *os.File
    mu sync.Mutex
    writeMu sync.Mutex
    closed bool
    done chan struct{}
    waitErr error
}

// StartLocalPTY is for trusted, explicit local plans only. It requires an
// absolute executable/cwd and an explicit environment; there is no shell
// interpolation, network/RPC route or implicit inheritance of provider secrets.
// Descendant group cleanup and independent execution credentials are not yet
// provided. Do not use this primitive to advertise production terminal support.
func StartLocalPTY(command *exec.Cmd,cols,rows int)(*LocalPTY,error){return startPTY(command,cols,rows,nil)}
func startPTY(command *exec.Cmd,cols,rows int,credential *syscall.Credential)(*LocalPTY,error){
    if command==nil||!filepath.IsAbs(command.Path)||!filepath.IsAbs(command.Dir)||command.Env==nil||command.Process!=nil||command.SysProcAttr!=nil||command.Stdin!=nil||command.Stdout!=nil||command.Stderr!=nil||cols<1||cols>4096||rows<1||rows>4096{return nil,ErrPlan}
    var control *os.File;var err error
    size:=&pty.Winsize{Cols:uint16(cols),Rows:uint16(rows)}
    if credential==nil{control,err=pty.StartWithSize(command,size)}else{
        var slave *os.File;control,slave,err=pty.Open()
        if err==nil{
            err=pty.Setsize(control,size)
            if err==nil{err=slave.Chown(int(credential.Uid),int(credential.Gid))}
            if err==nil{err=slave.Chmod(0600)}
            if err==nil{
                command.Stdin=slave;command.Stdout=slave;command.Stderr=slave
                command.SysProcAttr=&syscall.SysProcAttr{Credential:credential,Setsid:true,Setctty:true}
                err=command.Start()
            }
            slave.Close();if err!=nil{control.Close()}
        }
    }
    if err!=nil{return nil,err}
    // Keep the original descriptor for ioctl: calling File.Fd on the pollable
    // stream can change its blocking behavior. Create the I/O File only after
    // setting O_NONBLOCK so Go installs its poller and honors write deadlines.
    fd,err:=syscall.Dup(int(control.Fd()))
    if err==nil{syscall.CloseOnExec(fd);err=syscall.SetNonblock(fd,true)}
    if err!=nil{if fd>=0{syscall.Close(fd)};control.Close();command.Process.Kill();command.Wait();return nil,err}
    p:=&LocalPTY{command:command,control:control,stream:os.NewFile(uintptr(fd),"agenux-pty-stream"),done:make(chan struct{})}
    go func(){p.waitErr=command.Wait();close(p.done)}()
    return p,nil
}
func (p *LocalPTY) Read(data []byte)(int,error){
    n,err:=p.stream.Read(data)
    if errors.Is(err,syscall.EIO){err=io.EOF}
    return n,err
}
func (p *LocalPTY) Write(data []byte)(int,error){
    p.writeMu.Lock();defer p.writeMu.Unlock()
    if len(data)>262144{return 0,ErrPlan}
    if err:=p.stream.SetWriteDeadline(time.Now().Add(5*time.Second));err!=nil{return 0,err}
    return p.stream.Write(data)
}
func (p *LocalPTY) Resize(cols,rows int)error{
    if cols<1||cols>4096||rows<1||rows>4096{return ErrPlan}
    p.mu.Lock();defer p.mu.Unlock();if p.closed{return ErrClosed}
    return pty.Setsize(p.control,&pty.Winsize{Cols:uint16(cols),Rows:uint16(rows)})
}
func (p *LocalPTY) Size()(int,int,error){
    p.mu.Lock();defer p.mu.Unlock();if p.closed{return 0,0,ErrClosed}
    size,err:=pty.GetsizeFull(p.control);if err!=nil{return 0,0,err};return int(size.Cols),int(size.Rows),nil
}
func (p *LocalPTY) Wait()error{<-p.done;return p.waitErr}
func (p *LocalPTY) Done()<-chan struct{}{return p.done}
func (p *LocalPTY) Close()error{
    p.mu.Lock();defer p.mu.Unlock();if p.closed{return nil};p.closed=true
    err:=p.stream.Close();other:=p.control.Close();if err!=nil{return err};return other
}
// Stop acts on the exact os.Process handle created here, never a supplied PID.
// Detaching a terminal must not call this operation.
func (p *LocalPTY) Stop()error{
    err:=p.command.Process.Kill();p.Close()
    if errors.Is(err,os.ErrProcessDone){return nil};return err
}

// Shutdown requests termination of the exact child and waits for it to be
// reaped. Cancellation escalates to Kill; it never signals a recycled group ID.
// Callers must continue draining output until completion, then Close the PTY.
func (p *LocalPTY) Shutdown(ctx context.Context)error{
    if ctx==nil{return ErrPlan}
    select{case <-p.done:return p.Wait();default:}
    err:=p.command.Process.Signal(syscall.SIGTERM)
    if err!=nil&&!errors.Is(err,os.ErrProcessDone){return err}
    select{
    case <-p.done:return p.Wait()
    case <-ctx.Done():
        if err:=p.Stop();err!=nil{return err}
        p.Wait()
        return ctx.Err()
    }
}
