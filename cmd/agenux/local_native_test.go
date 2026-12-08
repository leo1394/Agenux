package main

import (
    "context"
    "fmt"
    "encoding/json"
    "net"
    "os"
    "os/exec"
    "os/signal"
    "syscall"
    "path/filepath"
    "reflect"
    "runtime"
    "strings"
    "testing"
    "time"
    "agenux-cli/internal/transport"
    "github.com/creack/pty"
)
func TestLocalModesEveryChunkBoundary(t *testing.T){
    input:=[]byte("é\x1b[?1000h\x1b[>1u\x1b[?2004l\x1b[>4;2m\x1b[31mhello\x1b[0m\x1bc\x1b=\x1b>世界")
    expected:="é\x1b[31mhello\x1b[0m世界"
    for split:=0;split<=len(input);split++{m:=localModes{};got:=append(m.feed(input[:split]),m.feed(input[split:])...);if string(got)!=expected{t.Fatalf("split %d: %q",split,got)}}
    m:=localModes{};if got:=string(m.feed([]byte("\x9b?1000hOK")));got!="OK"{t.Fatal(got)}
}
func TestLocalActionRejectsAmbiguousArguments(t *testing.T){
    for _,args:=range [][]string{nil,{"list","extra"},{"attach"},{"stop","id","--control"},{"external","bad"}}{if _,e:=parseLocalAction(args);e==nil{t.Fatal(args)}}
    action,e:=parseLocalAction([]string{"external","attach","target","--control"});if e!=nil||action.name!="external-attach"||!action.control{t.Fatal(action,e)}
}
func localTestSocket(t *testing.T)(string,*net.UnixListener){
    t.Helper();dir,e:=os.MkdirTemp("","ag-local-");if e!=nil{t.Fatal(e)};t.Cleanup(func(){os.RemoveAll(dir)});path:=filepath.Join(dir,"s");listener,e:=net.ListenUnix("unix",&net.UnixAddr{Name:path,Net:"unix"});if e!=nil{t.Fatal(e)};t.Cleanup(func(){listener.Close()});return path,listener
}
func TestLocalRPCQueuedEventAndRedactedError(t *testing.T){
    path,listener:=localTestSocket(t);peer,e:=net.DialUnix("unix",nil,&net.UnixAddr{Name:path,Net:"unix"});if e!=nil{t.Fatal(e)};server,e:=listener.AcceptUnix();if e!=nil{t.Fatal(e)};defer server.Close()
    c:=newLocalRPC(context.Background(),peer);defer c.close()
    go func(){reader:=transport.NewReader(server);request,_:=reader.Read();server.Write([]byte(`{"jsonrpc":"2.0","method":"terminal.ready","params":{"sessionId":"test"}}`+"\n"));reply,_:=json.Marshal(map[string]any{"jsonrpc":"2.0","id":request["id"],"error":map[string]any{"code":-1,"message":"private provider content"}});server.Write(append(reply,'\n'))}()
    e=c.call("session.list",map[string]any{},nil);if e==nil||strings.Contains(e.Error(),"private")||len(c.takePending())!=1{t.Fatal("unsafe RPC error or lost notification",e)}
}
func TestLocalNativePTYHelper(t *testing.T){
    path:=os.Getenv("AGENUX_LOCAL_PTY_TEST");if path==""{t.Skip("subprocess fixture")}
    peer,e:=net.DialUnix("unix",nil,&net.UnixAddr{Name:path,Net:"unix"});if e!=nil{t.Fatal(e)}
    ctx,cancel:=signal.NotifyContext(context.Background(),syscall.SIGTERM,syscall.SIGHUP);defer cancel()
    client:=newLocalRPC(ctx,peer);defer client.close();before,e:=privateTermios(0);if e!=nil{t.Fatal(e)}
    interval:=time.Minute;if os.Getenv("AGENUX_LOCAL_KEEPALIVE_TEST")=="1"{interval=50*time.Millisecond}
    e=runLocalTerminalInterval(client,"fixture",localOpened{AttachmentID:"a",RunID:"r",Role:"view",Epoch:1},interval)
    if os.Getenv("AGENUX_LOCAL_EXIT_TEST")==""&&e!=nil{t.Fatal(e)};after,e:=privateTermios(0);os.WriteFile(os.Getenv("AGENUX_LOCAL_DIAGNOSTIC"),[]byte(fmt.Sprintf("before=%+v after=%+v err=%v",before,after,e)),0600);if runtime.GOOS=="darwin"{before.Lflag &^= syscall.PENDIN;after.Lflag &^= syscall.PENDIN};if e!=nil||!reflect.DeepEqual(before,after){t.Fatalf("termios not restored: before=%+v after=%+v err=%v",before,after,e)}
}
func TestLocalNativePTYViewMenuDoesNotSubmitInput(t *testing.T){
    path,listener:=localTestSocket(t);command:=exec.Command(os.Args[0],"-test.run=^TestLocalNativePTYHelper$")
    diagnostic:=filepath.Join(t.TempDir(),"termios");command.Env=append(os.Environ(),"AGENUX_LOCAL_PTY_TEST="+path,"AGENUX_LOCAL_DIAGNOSTIC="+diagnostic);master,e:=pty.Start(command);if e!=nil{t.Fatal(e)};defer master.Close();defer func(){if command.ProcessState==nil{command.Process.Kill();command.Wait()}}()
    listener.SetDeadline(time.Now().Add(5*time.Second));server,e:=listener.AcceptUnix();if e!=nil{t.Fatal(e)};defer server.Close()
    observed:=make(chan string,1);go func(){var all strings.Builder;data:=make([]byte,4096);for{n,e:=master.Read(data);all.Write(data[:n]);if strings.Contains(all.String(),"Ctrl-]"){observed<-all.String();return};if e!=nil{observed<-all.String();return}}}()
    select{case output:=<-observed:if !strings.Contains(output,"Ctrl-]"){t.Fatal(output)};case <-time.After(5*time.Second):t.Fatal("raw terminal not ready")}
    if _,e=master.Write([]byte("must-not-submit\x1dq"));e!=nil{t.Fatal(e)}
    done:=make(chan error,1);go func(){done<-command.Wait()}();select{case e=<-done:if e!=nil{output,_:=os.ReadFile(diagnostic);t.Fatalf("%v: %s",e,output)};case <-time.After(5*time.Second):t.Fatal("menu did not exit")}
    server.SetReadDeadline(time.Now().Add(time.Second));packet,e:=transport.NewReader(server).Read();if e==nil{t.Fatal("view forwarded input",packet)}
}

func TestLocalNativePTYRestoresOnEOFAndSignal(t *testing.T){
    for _,mode:=range []string{"eof","signal"}{t.Run(mode,func(t *testing.T){
        path,listener:=localTestSocket(t);command:=exec.Command(os.Args[0],"-test.run=^TestLocalNativePTYHelper$")
        diagnostic:=filepath.Join(t.TempDir(),"termios");command.Env=append(os.Environ(),"AGENUX_LOCAL_PTY_TEST="+path,"AGENUX_LOCAL_EXIT_TEST="+mode,"AGENUX_LOCAL_DIAGNOSTIC="+diagnostic);master,e:=pty.Start(command);if e!=nil{t.Fatal(e)};defer master.Close();defer func(){if command.ProcessState==nil{command.Process.Kill();command.Wait()}}()
        listener.SetDeadline(time.Now().Add(5*time.Second));server,e:=listener.AcceptUnix();if e!=nil{t.Fatal(e)};defer server.Close()
        ready:=make(chan bool,1);go func(){var all strings.Builder;b:=make([]byte,4096);for{n,e:=master.Read(b);all.Write(b[:n]);if strings.Contains(all.String(),"Ctrl-]"){ready<-true;return};if e!=nil{ready<-false;return}}}()
        select{case ok:=<-ready:if !ok{t.Fatal("PTY startup failed")};case <-time.After(5*time.Second):t.Fatal("PTY timeout")}
        if mode=="eof"{server.Close()}else{if e=command.Process.Signal(syscall.SIGTERM);e!=nil{t.Fatal(e)}}
        done:=make(chan error,1);go func(){done<-command.Wait()}();select{case e=<-done:if e!=nil{output,_:=os.ReadFile(diagnostic);t.Fatalf("restore subprocess failed: %v: %s",e,output)};case <-time.After(5*time.Second):t.Fatal("restore did not finish")}
    })}
}

func TestLocalNativePTYIdleKeepalive(t *testing.T){
    path,listener:=localTestSocket(t);command:=exec.Command(os.Args[0],"-test.run=^TestLocalNativePTYHelper$")
    diagnostic:=filepath.Join(t.TempDir(),"termios");command.Env=append(os.Environ(),"AGENUX_LOCAL_PTY_TEST="+path,"AGENUX_LOCAL_KEEPALIVE_TEST=1","AGENUX_LOCAL_DIAGNOSTIC="+diagnostic)
    master,e:=pty.Start(command);if e!=nil{t.Fatal(e)};defer master.Close();defer func(){if command.ProcessState==nil{command.Process.Kill();command.Wait()}}()
    listener.SetDeadline(time.Now().Add(5*time.Second));server,e:=listener.AcceptUnix();if e!=nil{t.Fatal(e)};defer server.Close();reader:=transport.NewReader(server)
    for i:=0;i<3;i++{
        server.SetReadDeadline(time.Now().Add(time.Second));packet,e:=reader.Read();if e!=nil{t.Fatal("idle client sent no keepalive",e)}
        if string(packet["method"])!=`"agent.info"`||len(packet["id"])==0{t.Fatal("keepalive is not a correlated read-only call")}
        reply,_:=json.Marshal(map[string]any{"jsonrpc":"2.0","id":packet["id"],"result":map[string]any{}});if _,e=server.Write(append(reply,'\n'));e!=nil{t.Fatal(e)}
    }
    if _,e=master.Write([]byte("\x1dq"));e!=nil{t.Fatal(e)}
    done:=make(chan error,1);go func(){done<-command.Wait()}();select{case e=<-done:if e!=nil{t.Fatal(e)};case <-time.After(5*time.Second):t.Fatal("keepalive prevented detach")}
}
