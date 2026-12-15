//go:build darwin || linux

package process

import (
    "errors"
    "agenux-cli/internal/adapter"
    "context"
    "crypto/rand"
    "encoding/hex"
    "io"
    "os/exec"
    "path/filepath"
    "regexp"
    "strings"
    "syscall"
    "time"
)

var ErrPlan=errors.New("invalid local PTY plan")
var nativeEndpoint=regexp.MustCompile(`http://127\.0\.0\.1:([0-9]{1,5})(?:[^0-9])`)

// CreateLocalOpenCode is the explicit same-UID development implementation of
// adapter.Creator. Production must use an isolated backend; no CLI selects it.
// The directory must already be provisioned. It creates no model turn.
func CreateLocalOpenCode(parent context.Context,plan adapter.Plan)(string,error){return CreateOpenCode(parent,plan,nil)}
func CreateOpenCode(parent context.Context,plan adapter.Plan,credential *syscall.Credential)(string,error){
    if parent==nil{return "",ErrPlan}
    parent,cancel:=context.WithTimeout(parent,30*time.Second);defer cancel()
    var id string
    err:=WithOpenCode(parent,plan,credential,func(ctx context.Context,address,password string)error{create,err:=adapter.OpenCodeCreator(address,"agenux",password);if err!=nil{return err};id,err=create(ctx,plan);return err})
    return id,err
}
func WithOpenCode(parent context.Context,plan adapter.Plan,credential *syscall.Credential,call func(context.Context,string,string)error)error{
    if parent==nil||!filepath.IsAbs(plan.Executable)||!filepath.IsAbs(plan.Directory)||plan.Environment==nil{return ErrPlan}
    ctx,cancel:=context.WithCancel(context.WithoutCancel(parent));defer cancel()
    var secret [32]byte;if _,err:=rand.Read(secret[:]);err!=nil{return err}
    password:=hex.EncodeToString(secret[:])
    command:=exec.CommandContext(ctx,plan.Executable,"serve","--hostname","127.0.0.1","--port","0")
    command.SysProcAttr=&syscall.SysProcAttr{Credential:credential,Setsid:true};command.WaitDelay=time.Second
    command.Dir=plan.Directory;command.Env=[]string{}
    for _,value:=range plan.Environment{if strings.HasPrefix(value,"OPENCODE_SERVER_USERNAME=")||strings.HasPrefix(value,"OPENCODE_SERVER_PASSWORD="){continue};command.Env=append(command.Env,value)}
    command.Env=append(command.Env,"OPENCODE_SERVER_USERNAME=agenux","OPENCODE_SERVER_PASSWORD="+password)
    command.Stderr=io.Discard
    command.Cancel=func()error{if command.Process==nil{return nil};return syscall.Kill(-command.Process.Pid,syscall.SIGKILL)}
    output,err:=command.StdoutPipe();if err!=nil{return adapter.ErrNative}
    if err=command.Start();err!=nil{output.Close();return adapter.ErrNative}
    readerDone:=make(chan struct{});endpoint:=make(chan string,1)
    go func(){
        defer close(readerDone);defer close(endpoint)
        buffer:=make([]byte,1024);text:="";sent:=false;total:=0
        for{n,err:=output.Read(buffer);if n>0{
            if !sent{total+=n;if total>16384{cancel();return};text+=string(buffer[:n]);if match:=nativeEndpoint.FindStringSubmatch(text);match!=nil{endpoint<-"http://127.0.0.1:"+match[1];sent=true}}
        };if err!=nil{return}}
    }()
    defer func(){cancel();command.Cancel();output.Close();<-readerDone;command.Wait()}()
    startup:=time.NewTimer(30*time.Second);defer startup.Stop()
    var address string
    select{case address=<-endpoint:if address==""{return adapter.ErrNative};case <-ctx.Done():return adapter.ErrNative;case <-parent.Done():return parent.Err();case <-startup.C:return adapter.ErrNative}
    return call(parent,address,password)
}
