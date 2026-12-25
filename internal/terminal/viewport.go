package terminal

import (
    "encoding/json"
    "fmt"
    "io"
    "os"
    "strings"
    "sync/atomic"
    "unicode"

    "charm.land/cvt"
    uv "github.com/charmbracelet/ultraviolet"
    "github.com/charmbracelet/x/ansi"
)

// Only rendered rows cross the viewport boundary. Raw replay remains separate.
const (
    historyBytes = 64 << 20
    instanceBytes = 128 << 20
    historyRows = 100000
    pageBytes = 512 << 10
)

var retained atomic.Int64

func ViewportsEnabled()bool{return os.Getenv("AGENUX_DISABLE_VIEWPORT")!="1"}
func viewportSize(cols,rows int)bool{return cols>0&&rows>0&&cols<=400&&rows<=160}

type Line struct {
    Index uint64 `json:"index"`
    Text string `json:"text"`
}
type Screen struct {
    RunID string `json:"runId"`
    Seq uint64 `json:"seq"`
    BaseSeq uint64 `json:"baseSeq"`
    Full bool `json:"full"`
    Cols int `json:"cols"`
    Rows int `json:"rows"`
    CursorX int `json:"cursorX"`
    CursorY int `json:"cursorY"`
    CursorVisible bool `json:"cursorVisible"`
    Alternate bool `json:"alternate"`
    BracketedPaste bool `json:"bracketedPaste"`
    ApplicationCursor bool `json:"applicationCursor"`
    FirstLine uint64 `json:"firstLine"`
    NextLine uint64 `json:"nextLine"`
    Lines []Line `json:"lines"`
}
type History struct {
    RunID string `json:"runId"`
    FirstLine uint64 `json:"firstLine"`
    NextLine uint64 `json:"nextLine"`
    HasMore bool `json:"hasMore"`
    Truncated bool `json:"truncated"`
    TruncatedReason string `json:"truncatedReason,omitempty"`
    Lines []Line `json:"lines"`
}

type viewport struct {
    vt *cvt.Emulator
    history []string
    bytes int
    first,next uint64
    truncatedReason string
    paste,application bool
    cached []Line
    cachedSeq uint64
    cachedAlt bool
    replies []byte
    answer bool
}

// Start before the PTY pump, including for a legacy first attachment. The
// detached run keeps parsing output even when it has no viewers.
func (s *Session) EnableViewport(){
    s.mu.Lock();defer s.mu.Unlock()
    if s.finished||s.seq!=0||s.view!=nil||!viewportSize(s.cols,s.rows)||!ViewportsEnabled(){return}
    v:=&viewport{first:1,next:1}
    t:=cvt.NewEmulator(s.cols,s.rows)
    v.vt=t
    // Never connect the emulator's general-purpose input/clipboard pipe to
    // the PTY. The unbuffered pipe would otherwise block on device queries.
    _=t.InputPipe().(io.Closer).Close()
    t.Scrollback().SetSink(func(row uv.Line){v.push(renderLine(row,true))})
    t.SetCallbacks(cvt.Callbacks{
        EnableMode:func(m ansi.Mode){v.mode(m,true)},
        DisableMode:func(m ansi.Mode){v.mode(m,false)},
    })
    t.RegisterCsiHandler('J',func(p ansi.Params)bool{
        if n,_,_:=p.Param(0,0);n==3{v.clear()}
        return false
    })
    t.RegisterEscHandler('c',func()bool{v.clear();v.paste=false;v.application=false;return false})
    // No image decoding, clipboard or hyperlinks in the text-only protocol.
    t.RegisterApcHandler(func([]byte)bool{return true})
    t.RegisterDcsHandler('q',func(ansi.Params,[]byte)bool{return true})
    for _,cmd:=range []int{0,1,2,7,8,52}{t.RegisterOscHandler(cmd,func([]byte)bool{return true})}
    t.RegisterCsiHandler('n',func(p ansi.Params)bool{
        n,_,_:=p.Param(0,0)
        if n==6{pos:=t.CursorPosition();v.reply(fmt.Sprintf("\x1b[%d;%dR",pos.Y+1,pos.X+1))}
        if n==5{v.reply("\x1b[0n")}
        return true
    })
    t.RegisterCsiHandler('c',func(p ansi.Params)bool{if n,_,_:=p.Param(0,0);n==0{v.reply("\x1b[?1;2c")};return true})
    s.view=v
}

func(v *viewport)reply(data string){
    if v.answer&&len(v.replies)+len(data)<=1024{v.replies=append(v.replies,data...)}
}
func(v *viewport)mode(m ansi.Mode,on bool){
    switch m{case ansi.ModeCursorKeys:v.application=on;case ansi.ModeBracketedPaste:v.paste=on}
}
func(v *viewport)clear(){
    retained.Add(-int64(v.bytes))
    if len(v.history)>0{v.truncatedReason="cleared"}
    v.bytes=0;v.history=nil;v.first=v.next
}
func(v *viewport)drop(){
    n:=len(v.history[0])+32
    v.history[0]="";v.history=v.history[1:];v.bytes-=n;v.first++
    retained.Add(-int64(n))
}
func(v *viewport)push(line string){
    n:=len(line)+32
    v.next++
    for{
        used:=retained.Load()
        switch{
        case len(v.history)>=historyRows:v.truncatedReason="row-limit"
        case v.bytes+n>historyBytes:v.truncatedReason="byte-limit"
        case used+int64(n)>instanceBytes:v.truncatedReason="process-limit"
        default:
            if retained.CompareAndSwap(used,used+int64(n)){
                v.history=append(v.history,line);v.bytes+=n
                return
            }
            continue
        }
        if len(v.history)==0{v.first=v.next;return}
        v.drop()
    }
}

// Styles are generated from parsed attributes. Never forward an OSC link,
// C0/C1 control, or unbounded combining sequence supplied by the application.
func renderLine(row uv.Line,styled bool)string{
    var b strings.Builder
    var last uv.Style
    for i:=range row{
        cell:=&row[i]
        if cell.Width==0{continue}
        if styled&&!last.Equal(&cell.Style){
            b.WriteString(cell.Style.Diff(&last));last=cell.Style
        }
        switch{
        case cell.Content=="":b.WriteByte(' ')
        case len(cell.Content)>64:b.WriteRune('�')
        default:
            for _,r:=range cell.Content{if !unicode.IsControl(r){b.WriteRune(r)}}
        }
    }
    if !last.IsZero(){b.WriteString("\x1b[0m")}
    text:=strings.TrimRight(b.String()," ")
    if b.Cap()-len(text)>64{return strings.Clone(text)}
    return text
}

// A pathological row of long clusters can exceed the wire budget even
// without styling. Bound the encoded cost per cell while preserving columns.
func screenText(row uv.Line)string{
    text:=renderLine(row,true)
    if len(text)<=4000{
        if raw,_:=json.Marshal(text);len(raw)<=5400{return text}
    }
    text=renderLine(row,false)
    if raw,_:=json.Marshal(text);len(raw)<=5400{return text}
    for i:=range row{
        if raw,_:=json.Marshal(row[i].Content);len(raw)>15{
            row[i].Content="�"+strings.Repeat(" ",max(0,row[i].Width-1))
        }
    }
    return renderLine(row,false)
}

func (s *Session) readView(id,run string)(*viewport,error){
    if !s.clients[id].viewport||s.view==nil||s.finished{return nil,ErrNotFound}
    if s.runID!=run{return nil,ErrRun}
    return s.view,nil
}

// The cache is shared by all observers. A client behind the cache gets a
// full frame instead of a patch based on another client's last snapshot.
func (s *Session) Screen(id,run string,after *uint64)(Screen,error){
    s.mu.Lock();defer s.mu.Unlock()
    v,e:=s.readView(id,run);if e!=nil{return Screen{},e}
    if after!=nil&&*after>s.seq{return Screen{},ErrCursor}
    t:=v.vt;pos:=t.CursorPosition()
    full:=after==nil||*after!=v.cachedSeq||v.cached==nil||v.cachedAlt!=t.IsAltScreen()
    result:=Screen{RunID:run,Seq:s.seq,Full:full,Cols:s.cols,Rows:s.rows,CursorX:pos.X,CursorY:pos.Y,
        CursorVisible:!t.CursorHidden(),Alternate:t.IsAltScreen(),BracketedPaste:v.paste,ApplicationCursor:v.application,
        FirstLine:v.first,NextLine:v.next,Lines:[]Line{}}
    if !full{result.BaseSeq=*after}
    if v.cached==nil||s.seq!=v.cachedSeq{
        lines:=make([]Line,s.rows)
        row:=make(uv.Line,s.cols)
        for y:=range lines{
            for x:=range row{row[x]=*t.CellAt(x,y)}
            line:=Line{uint64(y),screenText(row)}
            lines[y]=line
            if !full&&v.cached[y]!=line{result.Lines=append(result.Lines,line)}
        }
        v.cached=lines;v.cachedSeq=s.seq;v.cachedAlt=result.Alternate
    }
    if full{result.Lines=append(result.Lines,v.cached...)}
    return result,nil
}

func (s *Session) Scrollback(id,run string,before *uint64,limit int)(History,error){
    s.mu.Lock();defer s.mu.Unlock()
    v,e:=s.readView(id,run);if e!=nil{return History{},e}
    if limit==0{limit=100}
    if limit<1||limit>200{return History{},ErrLimit}
    end:=v.next
    if before!=nil{end=*before;if end==0||end>v.next{return History{},ErrCursor}}
    h:=History{RunID:run,FirstLine:v.first,NextLine:v.next,Truncated:v.first>1,TruncatedReason:v.truncatedReason,Lines:[]Line{}}
    used:=0
    for end>v.first&&len(h.Lines)<limit{
        line:=Line{end-1,v.history[end-1-v.first]}
        raw,_:=json.Marshal(line)
        if used+len(raw)+1>pageBytes{break}
        used+=len(raw)+1;h.Lines=append(h.Lines,line);end--
    }
    h.HasMore=end>v.first
    for i,j:=0,len(h.Lines)-1;i<j;i,j=i+1,j-1{h.Lines[i],h.Lines[j]=h.Lines[j],h.Lines[i]}
    return h,nil
}

func(s *Session)canSize(cols,rows int)bool{
    if !dimensions(cols,rows){return false}
    if !viewportSize(cols,rows){for _,c:=range s.clients{if c.viewport{return false}}}
    return true
}

// The PTY coordinator serializes output, replies and controller changes.
func(s *Session)FlushReplies(w io.Writer){
    s.mu.Lock();defer s.mu.Unlock()
    if v:=s.view;v!=nil&&len(v.replies)>0{
        if s.clients[s.controller].viewport{_,_=w.Write(v.replies)}
        v.replies=v.replies[:0]
    }
}
