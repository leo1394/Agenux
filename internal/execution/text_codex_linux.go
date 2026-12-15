package execution

import (
    "bytes"
    "context"
    "io"
    "log"
    "net"
    "net/http"
    "net/http/httputil"
    "os"
    "os/exec"
    "path/filepath"
    "syscall"
    "time"

    "agenux-cli/internal/adapter"
)

func(rt TextRuntime)validateCodex()error{
    if rt.instanceID==""||rt.entry==""||rt.entry==rt.CodexAuthFile||os.Geteuid()==0||!adapter.ValidAstra(rt.Model)||rt.CAFile!=""{return adapter.ErrCodexText}
    for _,path:=range []string{rt.entry,rt.CodexAuthFile}{
        real,err:=filepath.EvalSymlinks(path)
        if err!=nil||!filepath.IsAbs(path)||real!=path{return adapter.ErrCodexText}
        info,err:=os.Lstat(path)
        if err!=nil||!info.Mode().IsRegular(){return adapter.ErrCodexText}
        owner:=info.Sys().(*syscall.Stat_t).Uid
        if path==rt.entry{
            if owner!=0||info.Mode().Perm()&0022!=0||info.Mode().Perm()&0001==0{return adapter.ErrCodexText}
        }else if owner!=uint32(os.Geteuid())||info.Mode().Perm()!=0600||filepath.Base(path)!="auth.json"{return adapter.ErrCodexText}
    }
    return checkSandbox()
}

// One isolated CLI per turn. The private network has no external route. Its
// only egress is a one-shot Responses request constrained by the parent.
func(rt TextRuntime)codexTurn(ctx context.Context,history []byte,emit func(string)error)error{
    if err:=rt.validateCodex();err!=nil{return err}
    self,err:=os.Executable();if err!=nil{return err}
    root,err:=os.MkdirTemp("","agx-turn-");if err!=nil{return err}
    defer os.RemoveAll(root)
    sock:=filepath.Join(root,"api.sock")
    listener,err:=net.Listen("unix",sock);if err!=nil{return err}
    child,cancel:=context.WithCancel(ctx)
    defer cancel()
    server:=http.Server{Handler:adapter.CodexHostGate(child,rt.Model,history,http.DefaultTransport,rt.tools),ReadTimeout:20*time.Second,MaxHeaderBytes:16384,ErrorLog:log.New(io.Discard,"",0)}
    defer server.Close()
    defer listener.Close()
    go server.Serve(listener)
    args:=[]string{"--unshare-all","--die-with-parent","--new-session","--clearenv","--cap-drop","ALL",
        "--ro-bind",self,"/worker","--ro-bind",rt.entry,"/codex","--ro-bind",sock,"/api.sock",
        "--tmpfs","/tmp","--tmpfs","/home","--tmpfs","/work","--proc","/proc","--dev","/dev",
        "--dir","/home/.codex","--ro-bind",rt.CodexAuthFile,"/home/.codex/auth.json",
        "--chdir","/work","--setenv","HOME","/home","--setenv","CODEX_HOME","/home/.codex",
        "--setenv","PATH","/nonexistent","--setenv","LANG","C.UTF-8","--","/worker","consumer","codex-worker",rt.Model}
    cmd:=exec.CommandContext(child,"/usr/bin/bwrap",args...)
    cmd.Env=[]string{"PATH=/usr/bin:/bin"}
    // Only the trusted gateway builds model input. Do not expose uploaded
    // bytes, past turns or a host path to the ephemeral CLI process.
    cmd.Stdin=bytes.NewReader([]byte("Respond to the current application message.\n"))
    cmd.WaitDelay=time.Second
    out,err:=cmd.StdoutPipe();if err!=nil{return err}
    if err=cmd.Start();err!=nil{return err}
    text,err:=adapter.CodexResult(out)
    if err!=nil{cancel()}
    if cmd.Wait()!=nil||err!=nil||ctx.Err()!=nil{return adapter.ErrCodexText}
    return emit(text)
}

// This process runs inside bubblewrap. The only listener belongs to this
// turn's loopback namespace. No HTTP requests are accepted from the host.
func CodexWorker(model string)error{
    if !adapter.ValidAstra(model)||os.Geteuid()==0||os.Getenv("CODEX_HOME")!="/home/.codex"{return adapter.ErrCodexText}
    self,err:=os.Executable();if err!=nil||self!="/worker"{return adapter.ErrCodexText}
    listener,err:=net.Listen("tcp4","127.0.0.1:0");if err!=nil{return err}
    defer listener.Close()
    tr:=&http.Transport{DialContext:func(ctx context.Context,_,_ string)(net.Conn,error){return (&net.Dialer{}).DialContext(ctx,"unix","/api.sock")}}
    proxy:=httputil.ReverseProxy{Transport:tr,Rewrite:func(p *httputil.ProxyRequest){p.Out.URL.Scheme="http";p.Out.URL.Host="localhost"}}
    server:=http.Server{Handler:&proxy,ReadHeaderTimeout:10*time.Second,MaxHeaderBytes:16384}
    defer server.Close()
    go server.Serve(listener)
    url:="http://"+listener.Addr().String()+"/v1"
    argv,err:=adapter.Lookup("codex").TextArgs(model,url);if err!=nil{return err}
    cmd:=exec.Command("/codex",argv...)
    cmd.Env=append(os.Environ(),"OPENAI_BASE_URL="+url)
    cmd.Stdin=os.Stdin;cmd.Stdout=os.Stdout
    if err=cmd.Run();err!=nil{return adapter.ErrCodexText}
    return nil
}

func(rt TextRuntime)catalogue(ctx context.Context,current string)(string,error){
    child,cancel:=context.WithTimeout(ctx,10*time.Second);defer cancel()
    // No API key, previous conversation, host home or network in catalogue mode.
    args:=[]string{"--unshare-all","--die-with-parent","--new-session","--clearenv","--cap-drop","ALL",
        "--ro-bind",rt.entry,"/codex","--tmpfs","/tmp","--tmpfs","/home","--tmpfs","/work","--proc","/proc","--dev","/dev",
        "--dir","/home/.codex","--chdir","/work","--setenv","HOME","/home","--setenv","CODEX_HOME","/home/.codex",
        "--setenv","PATH","/nonexistent","--setenv","LANG","C.UTF-8","--","/codex"}
    cmd:=exec.CommandContext(child,"/usr/bin/bwrap",append(args,adapter.CodexServerArgs()...)...)
    cmd.Env=[]string{"PATH=/usr/bin:/bin"};cmd.WaitDelay=time.Second
    in,err:=cmd.StdinPipe();if err!=nil{return "",err};defer in.Close()
    out,err:=cmd.StdoutPipe();if err!=nil{return "",err};defer out.Close()
    if err=cmd.Start();err!=nil{return "",err}
    stop:=context.AfterFunc(child,func(){out.Close()});defer stop()
    model,err:=adapter.CodexCatalogue(in,out,current)
    cancel();cmd.Wait()
    return model,err
}
