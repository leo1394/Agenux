//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/terminal"
    "context"
    "encoding/base64"
    "strings"
    "testing"
    "time"
)

func TestManagedDetachReplayAndExit(t *testing.T){
    p:=helper(t);m,err:=Manage(p,"[]");if err!=nil{t.Fatal(err)}
    mode:="control";a,q,err:=m.Attach("a","[]",terminal.OpenParams{Mode:&mode,Cols:80,Rows:24});if err!=nil{t.Fatal(err)}
    wait:=func(q *EventStream,marker string){t.Helper();ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel();for{e,ok:=q.Next(ctx);if !ok{t.Fatal("missing output",marker,ctx.Err())};data,_:=base64.StdEncoding.DecodeString(e.Frame.Data);if strings.Contains(string(data),marker){return}}}
    wait(q,"PTY_READY")
    if err=m.Input("a",terminal.ControlParams{AttachmentID:"a",Epoch:&a.Epoch},base64.StdEncoding.EncodeToString([]byte("delay\n")));err!=nil{t.Fatal(err)}
    m.Detach("a")
    if m.Snapshot().Attachments!=0{t.Fatal("detach failed")}
    deadline:=time.Now().Add(5*time.Second)
    for{replay,_:=m.Read(0);found:=false;for _,f:=range replay.Frames{data,_:=base64.StdEncoding.DecodeString(f.Data);if strings.Contains(string(data),"PTY_ECHO:delay"){found=true}};if found{break};if time.Now().After(deadline){t.Fatal("zero attachment output lost")};time.Sleep(10*time.Millisecond)}
    b,q,err:=m.Attach("b","[]",terminal.OpenParams{Mode:&mode,Cols:80,Rows:24});if err!=nil||b.RunID!=a.RunID{t.Fatal(b,err)}
    if err=m.Input("b",terminal.ControlParams{AttachmentID:"b",Epoch:&b.Epoch},base64.StdEncoding.EncodeToString([]byte("exit\n")));err!=nil{t.Fatal(err)}
    var order uint64;final,exit:=false,false
    ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
    for{e,ok:=q.Next(ctx)
        if !ok{if ctx.Err()!=nil||!final||!exit{t.Fatal("lost final output/exit",final,exit,ctx.Err())};return}
        if e.Order<=order{t.Fatal("event order regressed")};order=e.Order
        data,_:=base64.StdEncoding.DecodeString(e.Frame.Data);if strings.Contains(string(data),"PTY_FINAL"){final=true};if e.Kind=="exit"{if !final{t.Fatal("exit before final output")};exit=true}
    }
}
func TestManagedSlowPeerDetachesWithoutStopping(t *testing.T){
    p:=helper(t);m,err:=Manage(p,"[]");if err!=nil{t.Fatal(err)}
    mode:="control";_,q,err:=m.Attach("slow","[]",terminal.OpenParams{Mode:&mode,Cols:80,Rows:24});if err!=nil{t.Fatal(err)}
    // Exercise the same serialized delivery path without depending on PTY
    // coalescing or scheduler timing to fill exactly 256 notifications.
    m.mu.Lock();for i:=0;i<300;i++{events,_:=m.state.Output([]byte("x"));m.deliver(events)};m.mu.Unlock()
    if _,ok:=q.Next(context.Background());ok{t.Fatal("slow peer still streaming")}
    if s:=m.Snapshot();s.Attachments!=0||s.Finished{t.Fatal(s)}
    select{case <-p.Done():t.Fatal("overflow killed process");default:}
    m.Ready()
    view:="view";r,_,err:=m.Attach("new","[]",terminal.OpenParams{Mode:&view,Cols:80,Rows:24,AfterSeq:300,RunID:m.Snapshot().RunID});if err!=nil||!r.Ready{t.Fatal(r,err)}
    m.Detach("new")
}

type replayPTY struct{ProcessPTY}
func (replayPTY) Resize(int,int)error{return nil}

func TestManagedReplayBeforeLive(t *testing.T){
    state,err:=terminal.New("[]",80,24,0);if err!=nil{t.Fatal(err)}
    m:=&Managed{state:state,pty:replayPTY{},peers:map[string]*EventStream{}}
    output:=func(){t.Helper();events,err:=state.Output([]byte("x"));if err!=nil{t.Fatal(err)};m.deliver(events)}
    for i:=0;i<9000;i++{output()}
    run:=m.Snapshot().RunID
    view:="view";_,observer,err:=m.Attach("observer","[]",terminal.OpenParams{Mode:&view,Cols:80,Rows:24,AfterSeq:9000,RunID:run});if err!=nil{t.Fatal(err)}
    mode:="control";r,q,err:=m.Attach("new","[]",terminal.OpenParams{Mode:&mode,Cols:100,Rows:30});if err!=nil{t.Fatal(err)}
    if !r.OutputGap||r.FirstSeq<=1||r.LastSeq!=9000||r.LastSeq-r.FirstSeq<256||len(q.live)!=0||cap(q.live)!=256{t.Fatal(r,len(q.live),cap(q.live))}
    output();m.Ready()
    ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
    take:=func(q *EventStream,kind string,seq uint64)terminal.Event{
        t.Helper();e,ok:=q.Next(ctx);if !ok||e.Kind!=kind||e.Frame.Seq!=seq||e.RunID!=run{t.Fatal(kind,seq,e,ok,ctx.Err())};return e
    }
    for _,peer:=range []*EventStream{observer,q}{
        order:=take(peer,"control",0).Order
        if peer==q{
            for seq:=r.FirstSeq;seq<=r.LastSeq;seq++{
                e:=take(peer,"output",seq);if e.Order<=order||e.Frame.Cols!=80||e.Frame.Data!="eA=="{t.Fatal(e)};order=e.Order
            }
        }
        resize:=take(peer,"output",9001);if resize.Order<=order||resize.Frame.Cols!=100||resize.Frame.Data!=""{t.Fatal(resize)}
        take(peer,"output",9002);take(peer,"ready",0)
    }
    m.Detach("new")
    _,q,err=m.Attach("new","[]",terminal.OpenParams{Mode:&view,Cols:80,Rows:24,AfterSeq:8500,RunID:run});if err!=nil{t.Fatal(err)}
    stopped,stop:=context.WithCancel(ctx);stop()
    if _,ok:=q.Next(stopped);ok{t.Fatal("replay ignored cancellation")}
    take(q,"output",8501)
    m.Detach("new");if _,ok:=q.Next(ctx);ok{t.Fatal("replay continued after detach")}
}

func TestManagedSlowPeerDuringReplay(t *testing.T){
    state,err:=terminal.New("[]",80,24,0);if err!=nil{t.Fatal(err)}
    m:=&Managed{state:state,pty:replayPTY{},peers:map[string]*EventStream{}}
    for i:=0;i<512;i++{if _,err:=state.Output([]byte("x"));err!=nil{t.Fatal(err)}}
    mode:="control";r,slow,err:=m.Attach("slow","[]",terminal.OpenParams{Mode:&mode,Cols:80,Rows:24});if err!=nil{t.Fatal(err)}
    view:="view";_,fast,err:=m.Attach("fast","[]",terminal.OpenParams{Mode:&view,Cols:80,Rows:24,RunID:r.RunID,AfterSeq:r.LastSeq});if err!=nil{t.Fatal(err)}
    ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
    for i:=1;i<=257;i++{
        events,err:=state.Output([]byte("y"));if err!=nil{t.Fatal(err)};m.deliver(events)
        e,ok:=fast.Next(ctx);if !ok||e.Frame.Seq!=r.LastSeq+uint64(i){t.Fatal(i,e,ctx.Err())}
        if i==256&&!m.Attached("slow"){t.Fatal("replay consumed live capacity")}
    }
    if m.Attached("slow")||!m.Attached("fast")||m.Snapshot().Finished{t.Fatal(m.Snapshot())}
    if _,ok:=slow.Next(ctx);ok{t.Fatal("slow peer still replaying")}
    if e,ok:=fast.Next(ctx);!ok||e.Kind!="control"||e.ControllerAttachmentID!=""{t.Fatal("control not released",e)}
}

func TestViewportSlowPeerCoalescesChanges(t *testing.T){
    t.Setenv("AGENUX_DISABLE_VIEWPORT","0")
    state,err:=terminal.New("[]",80,24,0);if err!=nil{t.Fatal(err)}
    state.EnableViewport();defer state.Exit(0,"")
    m:=&Managed{state:state,pty:replayPTY{},peers:map[string]*EventStream{}}
    mode:="view"
    a,q,err:=m.Attach("slow","[]",terminal.OpenParams{Mode:&mode,Cols:80,Rows:24,ViewportVersion:1})
    if err!=nil||a.ViewportVersion!=1{t.Fatal(a,err)}
    for i:=0;i<1000;i++{
        events,err:=state.Output([]byte("x"));if err!=nil{t.Fatal(err)}
        m.deliver(events)
    }
    ctx,cancel:=context.WithTimeout(context.Background(),time.Second);defer cancel()
    e,ok:=q.Next(ctx)
    if !ok||e.Kind!="changed"||e.LastSeq!=1000||len(q.live)!=0||!m.Attached("slow"){t.Fatal(e,ok)}
    events,_:=state.Output([]byte("y"));m.deliver(events)
    if e,ok=q.Next(ctx);!ok||e.LastSeq!=1001{t.Fatal("stream stalled",e)}
}
