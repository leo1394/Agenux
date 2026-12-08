//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/terminal"
    "encoding/base64"
    "strings"
    "testing"
    "time"
)

func TestManagedDetachReplayAndExit(t *testing.T){
    p:=helper(t);m,err:=Manage(p,"[]");if err!=nil{t.Fatal(err)}
    mode:="control";a,q,err:=m.Attach("a","[]",terminal.OpenParams{Mode:&mode,Cols:80,Rows:24});if err!=nil{t.Fatal(err)}
    wait:=func(q <-chan terminal.Event,marker string){t.Helper();deadline:=time.NewTimer(5*time.Second);defer deadline.Stop();for{select{case e,ok:=<-q:if !ok{t.Fatal("attachment closed")};data,_:=base64.StdEncoding.DecodeString(e.Frame.Data);if strings.Contains(string(data),marker){return};case <-deadline.C:t.Fatal("missing output",marker)}}}
    wait(q,"PTY_READY")
    if err=m.Input("a",terminal.ControlParams{AttachmentID:"a",Epoch:&a.Epoch},base64.StdEncoding.EncodeToString([]byte("delay\n")));err!=nil{t.Fatal(err)}
    m.Detach("a")
    if m.Snapshot().Attachments!=0{t.Fatal("detach failed")}
    deadline:=time.Now().Add(5*time.Second)
    for{replay,_:=m.Read(0);found:=false;for _,f:=range replay.Frames{data,_:=base64.StdEncoding.DecodeString(f.Data);if strings.Contains(string(data),"PTY_ECHO:delay"){found=true}};if found{break};if time.Now().After(deadline){t.Fatal("zero attachment output lost")};time.Sleep(10*time.Millisecond)}
    b,q,err:=m.Attach("b","[]",terminal.OpenParams{Mode:&mode,Cols:80,Rows:24});if err!=nil||b.RunID!=a.RunID{t.Fatal(b,err)}
    if err=m.Input("b",terminal.ControlParams{AttachmentID:"b",Epoch:&b.Epoch},base64.StdEncoding.EncodeToString([]byte("exit\n")));err!=nil{t.Fatal(err)}
    var order uint64;final,exit:=false,false
    timer:=time.NewTimer(5*time.Second);defer timer.Stop()
    for{select{case e,ok:=<-q:
        if !ok{if !final||!exit{t.Fatal("lost final output/exit",final,exit)};return}
        if e.Order<=order{t.Fatal("event order regressed")};order=e.Order
        data,_:=base64.StdEncoding.DecodeString(e.Frame.Data);if strings.Contains(string(data),"PTY_FINAL"){final=true};if e.Kind=="exit"{if !final{t.Fatal("exit before final output")};exit=true}
    case <-timer.C:t.Fatal("managed exit timeout")}}
}
func TestManagedSlowPeerDetachesWithoutStopping(t *testing.T){
    p:=helper(t);m,err:=Manage(p,"[]");if err!=nil{t.Fatal(err)}
    mode:="control";_,q,err:=m.Attach("slow","[]",terminal.OpenParams{Mode:&mode,Cols:80,Rows:24});if err!=nil{t.Fatal(err)}
    // Exercise the same serialized delivery path without depending on PTY
    // coalescing or scheduler timing to fill exactly 256 notifications.
    m.mu.Lock();for i:=0;i<300;i++{events,_:=m.state.Output([]byte("x"));m.deliver(events)};m.mu.Unlock()
    for range q{}
    if s:=m.Snapshot();s.Attachments!=0||s.Finished{t.Fatal(s)}
    select{case <-p.Done():t.Fatal("overflow killed process");default:}
    m.Ready()
    view:="view";r,_,err:=m.Attach("new","[]",terminal.OpenParams{Mode:&view,Cols:80,Rows:24,AfterSeq:300,RunID:m.Snapshot().RunID});if err!=nil||!r.Ready{t.Fatal(r,err)}
    m.Detach("new")
}
