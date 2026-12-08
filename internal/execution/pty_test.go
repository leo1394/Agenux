//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/terminal"
    "bufio"
    "context"
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "os/signal"
    "syscall"
    "strings"
    "testing"
    "time"
)

func TestPTYHelper(t *testing.T){
    if os.Getenv("AGENUX_PTY_FIXTURE")!="1"{return}
    if os.Getenv("AGENUX_IGNORE_TERM")=="1"{signal.Ignore(syscall.SIGTERM)}
    fmt.Println("PTY_READY")
    scanner:=bufio.NewScanner(os.Stdin)
    for scanner.Scan(){if scanner.Text()=="exit"{fmt.Println("PTY_FINAL");return};if scanner.Text()=="delay"{time.Sleep(100*time.Millisecond)};fmt.Println("PTY_ECHO:"+scanner.Text())}
}
func helper(t *testing.T)*LocalPTY{
    t.Helper();cmd:=exec.Command(os.Args[0],"-test.run=^TestPTYHelper$");cmd.Dir=t.TempDir();cmd.Env=[]string{"AGENUX_PTY_FIXTURE=1","TERM=xterm-256color"}
    p,err:=StartLocalPTY(cmd,80,24);if err!=nil{t.Fatal(err)};t.Cleanup(func(){p.Stop();p.Wait()});return p
}
func TestRealPTYInputResizeAndFinalOutput(t *testing.T){
    p:=helper(t);lines:=make(chan string,64);readDone:=make(chan error,1)
    go func(){scanner:=bufio.NewScanner(p);for scanner.Scan(){lines<-scanner.Text()};readDone<-scanner.Err()}()
    waitFor:=func(marker string){t.Helper();timer:=time.NewTimer(5*time.Second);defer timer.Stop();for{select{case line:=<-lines:if strings.Contains(line,marker){return};case <-timer.C:t.Fatal("missing PTY marker",marker)}}}
    waitFor("PTY_READY")
    if cols,rows,err:=p.Size();err!=nil||cols!=80||rows!=24{t.Fatal(cols,rows,err)}
    if err:=p.Resize(100,30);err!=nil{t.Fatal(err)}
    if cols,rows,err:=p.Size();err!=nil||cols!=100||rows!=30{t.Fatal(cols,rows,err)}
    state,err:=terminal.New("[]",100,30,0);if err!=nil{t.Fatal(err)}
    control,view:="control","view"
    a,_,err:=state.Attach("a","[]",terminal.OpenParams{Mode:&control,Cols:100,Rows:30});if err!=nil{t.Fatal(err)}
    b,_,err:=state.Attach("b","[]",terminal.OpenParams{Mode:&view,Cols:100,Rows:30});if err!=nil{t.Fatal(err)}
    if _,err=state.ResizePTY("a",terminal.ControlParams{AttachmentID:"a",Epoch:&a.Epoch},125,39,p);err!=nil{t.Fatal(err)}
    if cols,rows,err:=p.Size();err!=nil||cols!=125||rows!=39{t.Fatal("authoritative PTY resize failed",cols,rows,err)}
    if err=state.WriteInput("b",terminal.ControlParams{AttachmentID:"b",Epoch:&b.Epoch},"YmFkCg==",p);err!=terminal.ErrReadOnly{t.Fatal(err)}
    if err=state.WriteInput("a",terminal.ControlParams{AttachmentID:"a",Epoch:&a.Epoch},"ZGVsYXkK",p);err!=nil{t.Fatal(err)}
    state.Detach("a");state.Detach("b")
    if state.Snapshot().Attachments!=0{t.Fatal("not detached")}
    waitFor("PTY_ECHO:delay")
    if _,err:=p.Write([]byte("exit\n"));err!=nil{t.Fatal(err)};waitFor("PTY_FINAL")
    select{case <-p.Done():if err:=p.Wait();err!=nil{t.Fatal(err)};case <-time.After(5*time.Second):t.Fatal("process not reaped")}
    select{case err:=<-readDone:if err!=nil{t.Fatal(err)};case <-time.After(5*time.Second):t.Fatal("output reader leaked")}
    p.Close();if err:=p.Resize(80,24);err!=ErrClosed{t.Fatal(err)}
}
func TestStopUnblocksReader(t *testing.T){
    p:=helper(t);done:=make(chan struct{});go func(){io.Copy(io.Discard,p);close(done)}()
    if err:=p.Stop();err!=nil{t.Fatal(err)}
    select{case <-p.Done():case <-time.After(5*time.Second):t.Fatal("stop did not reap child")}
    select{case <-done:case <-time.After(5*time.Second):t.Fatal("stop did not unblock reader")}
}
func TestPTYRequiresExplicitEnvironment(t *testing.T){
    cmd:=exec.Command(os.Args[0]);cmd.Dir=t.TempDir()
    if _,err:=StartLocalPTY(cmd,80,24);err!=ErrPlan{t.Fatal("inherited environment accepted",err)}
}

func TestShutdownReapsExactChild(t *testing.T){
    p:=helper(t)
    ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
    p.Shutdown(ctx)
    select{case <-p.Done():default:t.Fatal("shutdown returned before reaping")}
    // Repeated shutdown must only inspect the completed process handle.
    p.Shutdown(ctx)
}
func TestShutdownRejectsNilContext(t *testing.T){
    p:=helper(t)
    if err:=p.Shutdown(nil);!errors.Is(err,ErrPlan){t.Fatal(err)}
}

func TestShutdownCancellationKillsUnresponsiveChild(t *testing.T){
    cmd:=exec.Command(os.Args[0],"-test.run=^TestPTYHelper$");cmd.Dir=t.TempDir();cmd.Env=[]string{"AGENUX_PTY_FIXTURE=1","AGENUX_IGNORE_TERM=1","TERM=xterm-256color"}
    p,err:=StartLocalPTY(cmd,80,24);if err!=nil{t.Fatal(err)};defer p.Close();defer p.Stop()
    ready:=make(chan struct{});go func(){scanner:=bufio.NewScanner(p);for scanner.Scan(){if strings.Contains(scanner.Text(),"PTY_READY"){close(ready);return}}}()
    select{case <-ready:case <-time.After(5*time.Second):t.Fatal("fixture not ready")}
    ctx,cancel:=context.WithTimeout(context.Background(),100*time.Millisecond);defer cancel()
    if err:=p.Shutdown(ctx);!errors.Is(err,context.DeadlineExceeded){t.Fatal(err)}
    select{case <-p.Done():default:t.Fatal("cancelled shutdown did not reap")}
}
