package execution

import (
    "agenux-cli/internal/adapter"
    "io"
    "net"
    "os"
    "os/exec"
    "strings"
    "time"
)

// The private network has no route out. Bridge HTTPS proxy traffic only to
// the operator's dedicated credential gateway. Never fall back to host net.
func serveProvider(listener net.Listener,socket string){
    slots:=make(chan struct{},16)
    for{
        client,err:=listener.Accept();if err!=nil{return}
        select{case slots<-struct{}{}:default:client.Close();continue}
        go func(){
            defer func(){<-slots}()
            defer client.Close()
            peer,err:=net.DialTimeout("unix",socket,5*time.Second);if err!=nil{return}
            defer peer.Close()
            go func(){io.Copy(peer,client);peer.(*net.UnixConn).CloseWrite()}()
            io.Copy(client,peer)
        }()
    }
}

func HeadlessWorker(kind,model string)error{
    self,err:=os.Executable()
    d:=adapter.Lookup(kind)
    if err!=nil||self!="/worker"||os.Geteuid()==0||os.Getenv("HOME")!="/home"||d.Application().Mode!=adapter.HeadlessCLI{return ErrIsolation}
    listener,err:=net.Listen("tcp4","127.0.0.1:0");if err!=nil{return err}
    defer listener.Close()
    go serveProvider(listener,"/provider.sock")
    url:="http://"+listener.Addr().String()
    cmd,err:=headlessCommand(d,model,url,os.Stdin);if err!=nil{return err}
    cmd.Stdout=os.Stdout
    return cmd.Run()
}

func headlessCommand(d adapter.Definition,model,url string,input io.Reader)(*exec.Cmd,error){
    if d.Application().Mode!=adapter.HeadlessCLI{return nil,ErrIsolation}
    args,err:=d.TextArgs(model,"");if err!=nil{return nil,err}
    if d.CLI.PromptArgument(){
        data,err:=io.ReadAll(io.LimitReader(input,(128<<10)+1))
        if err!=nil||len(data)<2||len(data)>128<<10{return nil,ErrIsolation}
        args=append(args,strings.TrimSuffix(string(data),"\n"))
    }
    cmd:=exec.Command("/runtime/"+d.Type,args...)
    cmd.Env=[]string{"HOME=/home","PATH=/usr/bin:/usr/local/bin","LANG=C.UTF-8","HTTPS_PROXY="+url,"HTTP_PROXY="+url,"https_proxy="+url,"http_proxy="+url,
        "NODE_USE_ENV_PROXY=1","NODE_EXTRA_CA_CERTS=/ca.pem","SSL_CERT_FILE=/ca.pem","REQUESTS_CA_BUNDLE=/ca.pem"}
    cmd.Env=append(cmd.Env,d.CLI.ApplicationEnv(model)...)
    if !d.CLI.PromptArgument()&&!d.CLI.PromptFile(){cmd.Stdin=input}
    return cmd,nil
}
