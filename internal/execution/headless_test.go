package execution

import (
    "agenux-cli/internal/adapter"
    "context"
    "io"
    "net"
    "os"
    "os/exec"
    "path/filepath"
    "slices"
    "strings"
    "time"
    "testing"
)

func TestHeadlessExitBeforePublish(t *testing.T){
    for _,tc:=range []struct{command string;ok bool}{
        {"printf answer",true},{"printf diagnostic; exit 1",false},{"printf '\\033[31m'",false},
    }{
        ctx,cancel:=context.WithCancel(context.Background())
        cmd:=exec.CommandContext(ctx,"/bin/sh","-c",tc.command)
        var output string
        err:=runApplication(ctx,cancel,cmd,adapter.Lookup("claude-code"),adapter.TextLaunch{},func(text string)error{
            if cmd.ProcessState==nil||!cmd.ProcessState.Success(){t.Fatal("early answer")}
            output+=text;return nil
        })
        cancel()
        if (err==nil)!=tc.ok||tc.ok&&output!="answer"||!tc.ok&&output!=""{t.Fatal(tc,output,err)}
    }
}

func TestHeadlessWorkerArguments(t *testing.T){
    t.Setenv("AGENUX_HOST_SECRET","private")
    for _,kind:=range terminals{
        d:=adapter.Lookup(kind)
        p,err:=d.LaunchInput("selected-model",adapter.ModelInput{History:[]byte(`[{"role":"user","content":"--resume only-this-turn"}]`)})
        if err!=nil{t.Fatal(kind,err)}
        cmd,err:=headlessCommand(d,"selected-model","http://127.0.0.1:1234",p.Stdin)
        if err!=nil||cmd.Path!=p.Executable||!slices.Equal(cmd.Args[:len(p.Args)],p.Args){t.Fatal(kind,err)}
        modelSource:=strings.Join(append(cmd.Args,cmd.Env...)," ")
        if kind=="deepseek-harness"{
            if len(p.Files)!=1||p.Files[0].Path!="/model.yml"||!slices.Contains(cmd.Env,"DSH_PERMISSION_MODE=read-only"){t.Fatal("missing headless patch")}
            modelSource=string(p.Files[0].Data)
        }
        if kind=="zcode"{
            if len(p.Files)!=1||p.Files[0].Path!="/home/.zcode/v2/provider_config.json"{t.Fatal("missing model config")}
            modelSource=string(p.Files[0].Data)
        }
        if !slices.Contains(cmd.Env,"HOME=/home")||strings.Contains(strings.Join(cmd.Env," "),"AGENUX_HOST_SECRET")||
            !strings.Contains(modelSource,"selected-model"){t.Fatal("guest environment",kind)}
        var prompt string
        switch{
        case d.CLI.PromptArgument():
            if len(cmd.Args)!=len(p.Args)+1||cmd.Stdin!=nil{t.Fatal("prompt argument",kind)}
            prompt=cmd.Args[len(p.Args)]
        case d.CLI.PromptFile():prompt=string(p.Files[0].Data)
        default:
            body,err:=io.ReadAll(cmd.Stdin);if err!=nil{t.Fatal(err)}
            prompt=string(body)
        }
        if !strings.Contains(prompt,"only-this-turn")||slices.Contains(cmd.Args,"--resume"){t.Fatal("prompt split",kind)}
    }
}

func TestHeadlessProviderBridge(t *testing.T){
    root,err:=os.MkdirTemp("/tmp","agx-provider-");if err!=nil{t.Fatal(err)}
    defer os.RemoveAll(root)
    socket:=filepath.Join(root,"app.sock")
    upstream,err:=net.Listen("unix",socket);if err!=nil{t.Fatal(err)}
    defer upstream.Close()
    listener,err:=net.Listen("tcp4","127.0.0.1:0");if err!=nil{t.Fatal(err)}
    defer listener.Close()
    go serveProvider(listener,socket)
    go func(){
        peer,err:=upstream.Accept();if err!=nil{return}
        defer peer.Close()
        peer.SetDeadline(time.Now().Add(3*time.Second))
        io.Copy(peer,peer)
    }()
    c,err:=net.DialTimeout("tcp4",listener.Addr().String(),time.Second);if err!=nil{t.Fatal(err)}
    defer c.Close()
    c.SetDeadline(time.Now().Add(3*time.Second))
    if _,err=c.Write([]byte("test"));err!=nil{t.Fatal(err)}
    if err=c.(*net.TCPConn).CloseWrite();err!=nil{t.Fatal(err)}
    data,err:=io.ReadAll(c)
    if err!=nil||string(data)!="test"{t.Fatal("bridge",err)}
}
