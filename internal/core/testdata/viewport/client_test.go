package a2x

import (
    "context"
    "fmt"
    "net"
    "os"
    "strings"
    "testing"
    "time"
)

// Compiled inside Janus via go test -overlay by TestViewportJanus.
func TestAgenuxViewportPeer(t *testing.T){
    ctx,cancel:=context.WithTimeout(context.Background(),8*time.Second);defer cancel()
    check:=func(err error){t.Helper();if err!=nil{t.Fatal(err)}}
    fd:=os.NewFile(3,"synthetic")
    conn,err:=net.FileConn(fd);check(err);fd.Close();defer conn.Close()
    var code,second string
    _,err=fmt.Fscan(os.Stdin,&code,&second);check(err)
    c,err:=New(conn,nil,nil);check(err)
    check(c.Initialize(ctx));check(c.Verify(ctx,code))
    var info struct{Capabilities struct{TerminalMultiplex struct{ViewportVersion int}}}
    check(c.Call(ctx,"agent.info",map[string]any{},&info))
    if info.Capabilities.TerminalMultiplex.ViewportVersion!=1{t.Fatal("missing capability")}
    sid,err:=c.Open(ctx,"");check(err)
    _,err=c.TerminalEvents();check(err)
    changes:=c.ViewportChanges()
    check(c.OpenTerminalWithOptions(ctx,TerminalOptions{Mode:"control",Cols:40,Rows:4,ViewportVersion:1}))
    a:=c.Attachment()
    screen,err:=c.Snapshot(ctx,nil);check(err)
    if !screen.Full||len(screen.Lines)!=4||a.ViewportVersion!=1{t.Fatal("initial snapshot")}
    check(c.WriteTerminalInput(ctx,[]byte(strings.Repeat("中文 🌍\n",110)+"end\n"),a.Epoch))
    for screen.NextLine<=110{
        select{case <-ctx.Done():t.Fatal("missing change")
        case <-changes:
            next,err:=c.Snapshot(ctx,&screen.Seq);check(err)
            if next.RunID!=a.RunID||next.Seq<screen.Seq||!next.Full&&next.BaseSeq!=screen.Seq{t.Fatal("stale screen")}
            screen=next
        }
    }
    // Reconnect from a different client with a smaller local terminal. It
    // must see the same run without taking control or resizing the PTY.
    fd2:=os.NewFile(4,"second")
    remote,err:=net.FileConn(fd2);check(err);fd2.Close();defer remote.Close()
    viewer,err:=New(remote,nil,nil);check(err)
    check(viewer.Initialize(ctx));check(viewer.Verify(ctx,second))
    _,err=viewer.ResumeForViewing(ctx,sid);check(err)
    _,err=viewer.TerminalEvents();check(err)
    viewer.ViewportChanges()
    check(viewer.OpenTerminalWithOptions(ctx,TerminalOptions{Mode:"control",Cols:24,Rows:8,ViewportVersion:1}))
    live,err:=viewer.Snapshot(ctx,nil);check(err)
    if viewer.CanControl()||live.Cols!=40||live.Rows!=4||live.RunID!=a.RunID||!live.Full{t.Fatal("observer changed run")}
    page,err:=viewer.Scrollback(ctx,screen.NextLine);check(err)
    if !page.HasMore||len(page.Lines)!=100{t.Fatal("pagination")}
    older,err:=viewer.Scrollback(ctx,page.Lines[0].Index);check(err)
    if len(older.Lines)==0||older.Lines[len(older.Lines)-1].Index+1!=page.Lines[0].Index||older.Lines[0].Text!="中文 🌍"{t.Fatal("scrollback content")}
    check(viewer.AcquireTerminal(ctx,true))
    if !viewer.CanControl()||viewer.Attachment().Epoch<=a.Epoch{t.Fatal("explicit takeover")}
    if _,err=c.Snapshot(ctx,nil);err!=nil{t.Fatal("former controller cannot observe",err)}
    if _,err=viewer.Scrollback(ctx,page.Lines[0].Index);err!=nil{t.Fatal("history lost on takeover",err)}
}
