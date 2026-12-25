package terminal

import (
    "bytes"
    "encoding/json"
    "fmt"
    "os"
    "strings"
    "testing"
)

func viewportFixture(t *testing.T,cols,rows int)(*Session,OpenResult){
    t.Helper();t.Setenv("AGENUX_DISABLE_VIEWPORT","0")
    s,err:=New("[]",cols,rows,0);if err!=nil{t.Fatal(err)}
    s.EnableViewport();t.Cleanup(func(){s.Exit(0,"")})
    a,_,err:=s.Attach("a","[]",OpenParams{Mode:mode("control"),Cols:cols,Rows:rows,ViewportVersion:1})
    if err!=nil||a.ViewportVersion!=1{t.Fatal(a,err)}
    return s,a
}

func TestViewportSnapshotAndHistory(t *testing.T){
    s,a:=viewportFixture(t,24,3)
    initial,err:=s.Screen("a",a.RunID,nil)
    if err!=nil||!initial.Full||len(initial.Lines)!=3||initial.FirstLine!=1||initial.NextLine!=1{t.Fatal(initial,err)}
    data:=[]byte("first\r\nsecond\r\n你好🌍\r\n\x1b[32mgreen\x1b[0m\r\nlast")
    for _,b:=range data{
        events,e:=s.Output([]byte{b})
        if e!=nil||len(events)!=1||events[0].Kind!="changed"||events[0].Frame.Data!=""{t.Fatal(events,e)}
    }
    full,err:=s.Screen("a",a.RunID,nil)
    if err!=nil||!full.Full||full.Lines[0].Text!="你好🌍"||!strings.Contains(full.Lines[1].Text,"green")||full.Lines[2].Text!="last"{t.Fatal(full,err)}
    h,err:=s.Scrollback("a",a.RunID,nil,100)
    if err!=nil||len(h.Lines)!=2||h.Lines[0].Text!="first"||h.Lines[1].Text!="second"||h.NextLine!=3{t.Fatal(h,err)}
    events,_:=s.Output([]byte("\r\x1b[2Kupdated\x1b[?2004h\x1b[?1h\x1b[?25l"))
    delta,e:=s.Screen("a",a.RunID,&full.Seq)
    if e!=nil||delta.Full||delta.BaseSeq!=full.Seq||len(delta.Lines)!=1||delta.Lines[0]!=(Line{2,"updated"})||!delta.BracketedPaste||!delta.ApplicationCursor||delta.CursorVisible{t.Fatal(delta,e)}
    if path:=os.Getenv("AGENUX_VIEWPORT_FIXTURE");path!=""{
        sample:=map[string]any{"open":a,"snapshot":full,"delta":delta,"scrollback":h,"changed":map[string]any{"sessionId":"s","runId":a.RunID,"attachmentId":"a","seq":events[0].LastSeq}}
        raw,e:=json.Marshal(sample);if e!=nil{t.Fatal(e)}
        file,e:=os.OpenFile(path,os.O_WRONLY|os.O_CREATE|os.O_EXCL,0600);if e!=nil{t.Fatal(e)}
        defer file.Close();if _,e=file.Write(raw);e!=nil{t.Fatal(e)}
    }
    fallback,_:=s.Screen("a",a.RunID,&full.Seq);if !fallback.Full{t.Fatal("stale base")}
    if _,e=s.Screen("a",a.RunID,epoch(delta.Seq+1));e!=ErrCursor{t.Fatal(e)}
    s.Output([]byte("\x1b[?1049h\x1b[2Jalt\r\nx\r\ny\r\nz"))
    alt,_:=s.Screen("a",a.RunID,&delta.Seq)
    if !alt.Full||!alt.Alternate||alt.NextLine!=h.NextLine{t.Fatal(alt)}
    s.Output([]byte("\x1b[?1049l"))
    restored,_:=s.Screen("a",a.RunID,&alt.Seq)
    if !restored.Full||restored.Alternate||restored.Lines[2].Text!="updated"{t.Fatal(restored)}
}

func TestViewportDetachedScrollback(t *testing.T){
    s,a:=viewportFixture(t,80,6)
    s.Detach("a")
    chunk:=strings.Repeat("abcdefghijklmnopqrstuvwxyz0123456789\r\n",100)
    for i:=0;i<200;i++{if _,err:=s.Output([]byte(chunk));err!=nil{t.Fatal(err)}}
    raw,_:=s.Read(0);if !raw.OutputGap{t.Fatal("raw gap expected")}
    b,events,err:=s.Attach("b","[]",OpenParams{Cols:80,Rows:6,Mode:mode("view"),ViewportVersion:1})
    if err!=nil||b.RunID!=a.RunID||len(events)!=0||b.OutputGap{t.Fatal(b,len(events),err)}
    h,e:=s.Scrollback("b",b.RunID,nil,17)
    if e!=nil||!h.HasMore||h.Truncated||len(h.Lines)!=17||h.NextLine!=19996{t.Fatal(h.NextLine,e)}
    prev,_:=s.Scrollback("b",b.RunID,&h.Lines[0].Index,17)
    if prev.Lines[16].Index+1!=h.Lines[0].Index{t.Fatal("gap")}
    oldest,_:=s.Scrollback("b",b.RunID,epoch(2),1)
    if len(oldest.Lines)!=1||oldest.Lines[0].Index!=1||oldest.HasMore{t.Fatal(oldest)}
    if _,e=s.Screen("a",a.RunID,nil);e!=ErrNotFound{t.Fatal(e)}
    if _,e=s.Scrollback("b","other",nil,1);e!=ErrRun{t.Fatal(e)}
    if _,e=s.Scrollback("b",b.RunID,nil,201);e!=ErrLimit{t.Fatal(e)}
    s.Output([]byte("\x1b[3J"))
    cleared,_:=s.Scrollback("b",b.RunID,nil,100)
    if len(cleared.Lines)!=0||!cleared.Truncated||cleared.TruncatedReason!="cleared"||cleared.FirstLine!=h.NextLine{t.Fatal(cleared)}
}

func TestViewportLegacyAndReplies(t *testing.T){
    s,a:=viewportFixture(t,80,24)
    attach(t,s,"legacy","view")
    events,_:=s.Output([]byte("\x1b]52;c;secret\x07ok\x1b[6n"))
    var out bytes.Buffer;s.FlushReplies(&out)
    if out.String()!="\x1b[1;3R"||events[1].Kind!="output"||events[1].Frame.Data==""{t.Fatal(out.String(),events)}
    if _,e:=s.Screen("legacy",a.RunID,nil);e!=ErrNotFound{t.Fatal(e)}
    first,_:=s.Screen("a",a.RunID,nil);if first.Lines[0].Text!="ok"{t.Fatal(first.Lines[0])}
    if _,e:=s.Resize("a",ControlParams{AttachmentID:"a",Epoch:&a.Epoch},100,28);e!=nil{t.Fatal(e)}
    resized,_:=s.Screen("a",a.RunID,&first.Seq)
    if !resized.Full||len(resized.Lines)!=28{t.Fatal(resized)}
    s.Detach("a");s.Output([]byte("\x1b[6n"));out.Reset();s.FlushReplies(&out)
    if out.Len()!=0{t.Fatal("viewer caused input")}
}

func BenchmarkViewportOutput(b *testing.B){
    for _,width:=range []int{80,160}{
        b.Run(fmt.Sprint(width),func(b *testing.B){
            s,_:=New("[]",width,24,0);s.EnableViewport();defer s.Exit(0,"")
            chunk:=bytes.Repeat([]byte("\x1b[32mexample output\x1b[0m 中文\r\n"),100)
            b.SetBytes(int64(len(chunk)));b.ReportAllocs();b.ResetTimer()
            for i:=0;i<b.N;i++{s.Output(chunk)}
        })
    }
}

func TestViewportBudgets(t *testing.T){
    base:=retained.Load()
    s,a:=viewportFixture(t,80,6)
    for i:=0;i<=historyRows;i++{s.view.push("small")}
    h,err:=s.Scrollback("a",a.RunID,epoch(2),100)
    if err!=nil||h.FirstLine!=2||!h.Truncated||h.TruncatedReason!="row-limit"||len(h.Lines)!=0{t.Fatal(h,err)}
    large:=strings.Repeat("<",4000)
    for i:=0;i<20000;i++{s.view.push(large)}
    if s.view.bytes>historyBytes||s.view.first<=2{t.Fatal("byte budget")}
    h,err=s.Scrollback("a",a.RunID,nil,200)
    raw,_:=json.Marshal(h)
    if err!=nil||!h.HasMore||h.TruncatedReason!="byte-limit"||len(raw)>pageBytes+256||len(h.Lines)==0{t.Fatal(len(raw),err)}
    s.Exit(0,"")
    if retained.Load()!=base{t.Fatal("retained history after exit")}
}

func TestViewportReconnectReference(t *testing.T){
    s,a:=viewportFixture(t,18,6)
    ref,b:=viewportFixture(t,18,6)
    s.Detach("a")
    source:="123456789012345678softwrap\r\n中文🌍\r\n\x1b[31mred\x1b[0m\x1b[?1049h\x1b[Hredraw\x1b[2Jfull\x1b[?1049l\x1b[1Gok"
    ref.Output([]byte(source))
    for _,x:=range []byte(source){s.Output([]byte{x})}
    resumed,_,err:=s.Attach("next","[]",OpenParams{Cols:18,Rows:6,Mode:mode("control"),ViewportVersion:1})
    if err!=nil||a.RunID!=resumed.RunID{t.Fatal(err)}
    compare:=func(){
        t.Helper()
        left,err:=s.Screen("next",a.RunID,nil);if err!=nil{t.Fatal(err)}
        right,err:=ref.Screen("a",b.RunID,nil);if err!=nil{t.Fatal(err)}
        left.RunID=right.RunID;left.Seq=right.Seq
        x,_:=json.Marshal(left);y,_:=json.Marshal(right)
        if !bytes.Equal(x,y){t.Fatal(left.Lines,right.Lines)}
    }
    compare()
    for _,size:=range [][2]int{{9,7},{32,8},{14,4}}{
        if _,err=s.Resize("next",ControlParams{AttachmentID:"next",Epoch:&resumed.Epoch},size[0],size[1]);err!=nil{t.Fatal(err)}
        if _,err=ref.Resize("a",ControlParams{AttachmentID:"a",Epoch:&b.Epoch},size[0],size[1]);err!=nil{t.Fatal(err)}
        compare()
    }
}

func BenchmarkViewportFetch(b *testing.B){
    s,_:=New("[]",120,36,0);s.EnableViewport();defer s.Exit(0,"")
    a,_,_:=s.Attach("a","[]",OpenParams{Mode:mode("control"),Cols:120,Rows:36,ViewportVersion:1})
    s.Output(bytes.Repeat([]byte("\x1b[32mexample output\x1b[0m 中文\r\n"),2000))
    b.Run("first",func(b *testing.B){
        for i:=0;i<b.N;i++{s.view.cached=nil;s.Screen("a",a.RunID,nil)}
    })
    b.Run("page",func(b *testing.B){
        for i:=0;i<b.N;i++{s.Scrollback("a",a.RunID,nil,100)}
    })
}

func TestViewportMaxGeometry(t *testing.T){
    s,a:=viewportFixture(t,400,160)
    line:=strings.Repeat("a"+strings.Repeat("\u0300",10),400)
    for i:=0;i<160;i++{
        if _,err:=s.Output([]byte(line+"\r\n"));err!=nil{t.Fatal(err)}
    }
    screen,err:=s.Screen("a",a.RunID,nil)
    raw,_:=json.Marshal(screen)
    if err!=nil||len(raw)>900000||len(screen.Lines)!=160{t.Fatal(err,len(raw))}
    if _,err=s.Resize("a",ControlParams{AttachmentID:"a",Epoch:&a.Epoch},401,160);err!=ErrDimensions{t.Fatal(err)}
    if _,err=s.Resize("a",ControlParams{AttachmentID:"a",Epoch:&a.Epoch},120,40);err!=nil{t.Fatal(err)}
}

func TestViewportParallelRuns(t *testing.T){
    base:=retained.Load()
    const runs=8
    done:=make(chan bool,runs)
    for i:=0;i<runs;i++{
        s,a:=viewportFixture(t,120,36)
        go func(){
            chunk:=bytes.Repeat([]byte("\x1b[32msynthetic terminal row\x1b[0m 中文\r\n"),100)
            for j:=0;j<200;j++{s.Output(chunk)}
            h,err:=s.Scrollback("a",a.RunID,nil,100)
            s.Exit(0,"")
            done<-err==nil&&len(h.Lines)==100&&h.NextLine==19966
        }()
    }
    for i:=0;i<runs;i++{if !<-done{t.Error("lost retained history")}}
    if retained.Load()!=base{t.Fatal("parallel budget leak")}
}
