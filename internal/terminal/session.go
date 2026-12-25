// Package terminal implements the candidate's in-memory control state machine.
// Methods return immutable event batches; the future PTY/transport coordinator
// must deliver them in Event.Order order. No event callback runs under this
// package's lock. Bounded PTY writes serialize with control transitions; detach
// never stops an execution process.
package terminal

import (
    "crypto/rand"
    "encoding/base64"
    "errors"
    "fmt"
    "io"
    "regexp"
    "sync"
)

var ErrNotFound=errors.New("SESSION_NOT_FOUND")
var ErrStale=errors.New("STALE_CONTROL")
var ErrReadOnly=errors.New("READ_ONLY_ATTACHMENT")
var ErrCatalog=errors.New("TOOL_CATALOG_MISMATCH")
var ErrInFlight=errors.New("CLIENT_TOOL_IN_FLIGHT")
var ErrDetached=errors.New("CLIENT_DETACHED")
var ErrCursor=errors.New("INVALID_OUTPUT_CURSOR")
var ErrRun=errors.New("OUTPUT_RUN_MISMATCH")
var ErrMode=errors.New("INVALID_TERMINAL_MODE")
var ErrConflict=errors.New("CONTROL_CONFLICT")
var ErrInput=errors.New("INVALID_TERMINAL_INPUT")
var ErrDimensions=errors.New("Invalid terminal size")
var ErrLimit=errors.New("TERMINAL_LIMIT_REACHED")
const maxSafe=uint64(9007199254740991)
var encoded=regexp.MustCompile(`^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$`)

type Frame struct {
    Seq uint64 `json:"seq"`
    Data string `json:"data"`
    RunID string `json:"runId"`
    Cols int `json:"cols"`
    Rows int `json:"rows"`
}
type Summary struct {
    AttachmentID string `json:"attachmentId"`
    Role string `json:"role"`
    Epoch uint64 `json:"epoch"`
    RunID string `json:"runId"`
    Cols int `json:"cols"`
    Rows int `json:"rows"`
    ObserveOnly bool `json:"observeOnly,omitempty"`
    Ready bool `json:"ready"`
}
type OpenResult struct {
    ViewportVersion int `json:"viewportVersion,omitempty"`
    Summary
    FirstSeq uint64 `json:"firstSeq"`
    LastSeq uint64 `json:"lastSeq"`
    OutputGap bool `json:"outputGap"`
    Reattached bool `json:"reattached,omitempty"`
}
type Replay struct {
    Frames []Frame `json:"frames"`
    FirstSeq uint64 `json:"firstSeq"`
    LastSeq uint64 `json:"lastSeq"`
    RunID string `json:"runId"`
    OutputGap bool `json:"outputGap"`
}
type OpenParams struct {
    ViewportVersion int `json:"viewportVersion,omitempty"`
    Mode *string `json:"mode"`
    Cols int `json:"cols"`
    Rows int `json:"rows"`
    AfterSeq uint64 `json:"afterSeq"`
    RunID string `json:"runId"`
}
type ControlParams struct {
    AttachmentID string `json:"attachmentId"`
    Epoch *uint64 `json:"epoch"`
    ExpectedEpoch *uint64 `json:"expectedEpoch"`
    Takeover bool `json:"takeover"`
}
// Event payloads are value copies, not references to mutable session state.
// Order is internal (not the A2X output cursor); Frame.Seq remains the cursor.
type Event struct {
    Order uint64
    AttachmentID string
    Kind string
    RunID string
    Epoch uint64
    ControllerAttachmentID string
    Frame Frame
    ExitCode int
    ExitReason string
    LastSeq uint64
}
type client struct{catalog string;modern,viewport bool}
type Session struct {
    mu sync.Mutex
    catalog string
    clients map[string]client
    order []string
    controller string
    epoch uint64
    runID string
    cols,rows int
    ready,finished bool
    frames []Frame
    bytes,maxBytes int
    seq,eventSeq uint64
    view *viewport
    pending int
}
func New(catalog string,cols,rows,maxBytes int)(*Session,error){
    if !dimensions(cols,rows){return nil,ErrDimensions}
    if maxBytes==0{maxBytes=524288};if maxBytes<0||maxBytes>1048576{return nil,ErrLimit}
    var id [16]byte;if _,err:=rand.Read(id[:]);err!=nil{return nil,err};id[6]=id[6]&15|64;id[8]=id[8]&63|128
    run:=fmt.Sprintf("%x-%x-%x-%x-%x",id[:4],id[4:6],id[6:8],id[8:10],id[10:])
    return &Session{catalog:catalog,clients:map[string]client{},runID:run,cols:cols,rows:rows,maxBytes:maxBytes,frames:[]Frame{}},nil
}
func dimensions(cols,rows int)bool{return cols>=1&&cols<=4096&&rows>=1&&rows<=4096}
func (s *Session) summary(id string)Summary{
    role:="view";if s.controller==id&&id!=""{role="control"}
    return Summary{AttachmentID:id,Role:role,Epoch:s.epoch,RunID:s.runID,Cols:s.cols,Rows:s.rows,Ready:s.ready}
}
func (s *Session) event(id,kind string)Event{s.eventSeq++;return Event{Order:s.eventSeq,AttachmentID:id,Kind:kind,RunID:s.runID,Epoch:s.epoch,ControllerAttachmentID:s.controller}}
func (s *Session) broadcast(kind string)[]Event{events:=[]Event{};for _,id:=range s.order{events=append(events,s.event(id,kind))};return events}
func (s *Session) read(after uint64)(Replay,error){
    if after>maxSafe||after>s.seq{return Replay{},ErrCursor}
    first:=s.seq+1;if len(s.frames)>0{first=s.frames[0].Seq}
    frames:=[]Frame{};for _,frame:=range s.frames{if frame.Seq>after{frames=append(frames,frame)}}
    return Replay{Frames:frames,FirstSeq:first,LastSeq:s.seq,RunID:s.runID,OutputGap:after<first-1},nil
}
func (s *Session) Read(after uint64)(Replay,error){s.mu.Lock();defer s.mu.Unlock();return s.read(after)}
func (s *Session) Attach(id,catalog string,p OpenParams)(OpenResult,[]Event,error){
    s.mu.Lock();defer s.mu.Unlock();return s.attach(id,catalog,p,nil)
}
// AttachPTY validates the entire attachment before applying its initial control
// geometry. A failed ioctl publishes neither authority nor attachment state.
func (s *Session) AttachPTY(id,catalog string,p OpenParams,device interface{Resize(int,int)error})(OpenResult,[]Event,error){
    s.mu.Lock();defer s.mu.Unlock()
    if device==nil{return OpenResult{},nil,ErrDimensions}
    return s.attach(id,catalog,p,device.Resize)
}
func (s *Session) attach(id,catalog string,p OpenParams,resize func(int,int)error)(OpenResult,[]Event,error){
    if !dimensions(p.Cols,p.Rows){return OpenResult{},nil,ErrDimensions}
    if s.finished||id==""{return OpenResult{},nil,ErrNotFound}
    modern:=p.Mode!=nil;mode:="";if modern{mode=*p.Mode;if mode!="view"&&mode!="control"{return OpenResult{},nil,ErrMode}}
    if p.AfterSeq>0&&p.RunID!=s.runID{return OpenResult{},nil,ErrRun}
    if p.ViewportVersion<0||p.ViewportVersion>1||p.ViewportVersion==1&&(!modern||p.AfterSeq!=0){return OpenResult{},nil,ErrMode}
    version:=0
    if p.ViewportVersion==1&&s.view!=nil&&viewportSize(p.Cols,p.Rows){version=1}
    replay:=Replay{FirstSeq:s.seq+1,LastSeq:s.seq}
    if version==0{var err error;replay,err=s.read(p.AfterSeq);if err!=nil{return OpenResult{},nil,err}}
    if c,exists:=s.clients[id];exists{if c.viewport!=(version==1){return OpenResult{},nil,ErrMode};return OpenResult{version,s.summary(id),replay.FirstSeq,replay.LastSeq,replay.OutputGap,true},nil,nil}
    if !modern&&s.controller!=""{return OpenResult{},nil,errors.New("Terminal already attached")}
    if (!modern||mode=="control"&&s.controller=="")&&catalog!=s.catalog{return OpenResult{},nil,ErrCatalog}
    if len(s.clients)>=128{return OpenResult{},nil,ErrLimit}
    if s.controller==""&&mode!="view"&&!s.canSize(p.Cols,p.Rows){return OpenResult{},nil,ErrDimensions}
    if s.controller==""&&mode!="view"&&resize!=nil{if err:=resize(p.Cols,p.Rows);err!=nil{return OpenResult{},nil,err}}
    s.clients[id]=client{catalog,modern,version==1};s.order=append(s.order,id)
    events:=[]Event{}
    takeControl:=s.controller==""&&mode!="view"
    if takeControl{
        s.controller=id;s.epoch++
        events=append(events,s.broadcast("control")...)
    }
    for _,frame:=range replay.Frames{event:=s.event(id,"output");event.Frame=frame;events=append(events,event)}
    // A successful resize creates a new frame after the replay cursor.
    if takeControl{events=append(events,s.setSize(p.Cols,p.Rows)...)}
    return OpenResult{version,s.summary(id),replay.FirstSeq,replay.LastSeq,replay.OutputGap,false},events,nil
}
func (s *Session) validate(id string,p ControlParams,control bool)error{
    c,ok:=s.clients[id];if !ok{return ErrNotFound}
    if c.modern&&(p.AttachmentID!=id||p.Epoch==nil||*p.Epoch!=s.epoch){return ErrStale}
    if control&&s.controller!=id{return ErrReadOnly};return nil
}
func (s *Session) Acquire(id string,p ControlParams)(Summary,[]Event,error){
    s.mu.Lock();defer s.mu.Unlock()
    c,ok:=s.clients[id];if !ok||p.AttachmentID!=id{return Summary{},nil,ErrNotFound}
    if p.ExpectedEpoch==nil||*p.ExpectedEpoch!=s.epoch{return Summary{},nil,ErrStale}
    if s.controller!=""&&s.controller!=id&&!p.Takeover{return Summary{},nil,ErrConflict}
    if c.catalog!=s.catalog{return Summary{},nil,ErrCatalog}
    if s.pending>0&&s.controller!=id{return Summary{},nil,ErrInFlight}
    events:=[]Event{};if s.controller!=id{s.controller=id;s.epoch++;events=s.broadcast("control")}
    return s.summary(id),events,nil
}
func (s *Session) Release(id string,p ControlParams)(Summary,[]Event,error){
    s.mu.Lock();defer s.mu.Unlock();if err:=s.validate(id,p,false);err!=nil{return Summary{},nil,err}
    events:=[]Event{};if s.controller==id{s.controller="";s.epoch++;events=s.broadcast("control")};return s.summary(id),events,nil
}
func (s *Session) Detach(id string)[]Event{
    s.mu.Lock();defer s.mu.Unlock()
    delete(s.clients,id);for i,name:=range s.order{if name==id{s.order=append(s.order[:i],s.order[i+1:]...);break}}
    if s.controller==id{s.controller="";s.epoch++;return s.broadcast("control")};return nil
}
func (s *Session) input(id string,p ControlParams,data string)([]byte,error){
    if err:=s.validate(id,p,true);err!=nil{return nil,err}
    if len(data)>349528||!encoded.MatchString(data){return nil,ErrInput}
    decoded,err:=base64.StdEncoding.DecodeString(data);if err!=nil{return nil,ErrInput};return decoded,nil
}
// WriteInput holds the authority lock through the PTY write, so takeover cannot
// occur between validation and I/O. The trusted sink must enforce a bounded write
// deadline (LocalPTY does); it must not call back into this Session.
func (s *Session) WriteInput(id string,p ControlParams,data string,sink io.Writer)error{
    s.mu.Lock();defer s.mu.Unlock()
    decoded,err:=s.input(id,p,data);if err!=nil{return err}
    if sink==nil{return ErrInput}
    n,err:=sink.Write(decoded);if err==nil&&n!=len(decoded){err=io.ErrShortWrite};return err
}
func (s *Session) setSize(cols,rows int)[]Event{
    changed:=s.cols!=cols||s.rows!=rows;s.cols=cols;s.rows=rows
    if changed&&s.view!=nil{
        if !viewportSize(cols,rows){s.view.clear();s.view=nil}else{s.view.cached=nil;s.view.vt.Resize(cols,rows)}
    }
    if changed{return s.output("")};return nil
}
func (s *Session) Resize(id string,p ControlParams,cols,rows int)([]Event,error){
    s.mu.Lock();defer s.mu.Unlock();if err:=s.validate(id,p,true);err!=nil{return nil,err}
    if !s.canSize(cols,rows){return nil,ErrDimensions};return s.setSize(cols,rows),nil
}
// ResizePTY publishes new geometry only after a successful bounded ioctl.
// The trusted device must not call back into this Session.
func (s *Session) ResizePTY(id string,p ControlParams,cols,rows int,device interface{Resize(int,int)error})([]Event,error){
    s.mu.Lock();defer s.mu.Unlock();if err:=s.validate(id,p,true);err!=nil{return nil,err}
    if !s.canSize(cols,rows)||device==nil{return nil,ErrDimensions}
    if err:=device.Resize(cols,rows);err!=nil{return nil,err};return s.setSize(cols,rows),nil
}
func (s *Session) output(data string)[]Event{
    if s.finished{return nil}
    s.seq++;frame:=Frame{s.seq,data,s.runID,s.cols,s.rows};s.frames=append(s.frames,frame);s.bytes+=len(data)+64
    for s.bytes>s.maxBytes&&len(s.frames)>0{s.bytes-=len(s.frames[0].Data)+64;s.frames[0]=Frame{};s.frames=s.frames[1:]}
    events:=s.broadcast("output");for i:=range events{if s.clients[events[i].AttachmentID].viewport{events[i].Kind="changed";events[i].LastSeq=s.seq}else{events[i].Frame=frame}};return events
}
func (s *Session) Output(data []byte)([]Event,error){
    s.mu.Lock();defer s.mu.Unlock()
    if s.finished{return nil,nil};if len(data)>262144||s.seq>=maxSafe{return nil,ErrLimit}
    if s.view!=nil{
        v:=s.view;v.answer=s.clients[s.controller].viewport;v.replies=v.replies[:0]
        if _,err:=v.vt.Write(data);err!=nil{return nil,err}
    }
    return s.output(base64.StdEncoding.EncodeToString(data)),nil
}
func (s *Session) MarkReady()[]Event{s.mu.Lock();defer s.mu.Unlock();if s.finished||s.ready{return nil};s.ready=true;return s.broadcast("ready")}
func (s *Session) Exit(code int,reason string)[]Event{
    s.mu.Lock();defer s.mu.Unlock();if s.finished{return nil};s.finished=true
    if reason==""{reason="process-exited"};events:=s.broadcast("exit")
    for i:=range events{events[i].ExitCode=code;events[i].ExitReason=reason;events[i].LastSeq=s.seq}
    if s.view!=nil{s.view.clear();s.view=nil}
    s.clients=map[string]client{};s.order=nil;s.controller="";return events
}

type ToolCall struct{session *Session;owner string;once sync.Once}
func (call *ToolCall) AttachmentID()string{return call.owner}
func (call *ToolCall) Complete(){call.once.Do(func(){call.session.mu.Lock();call.session.pending--;call.session.mu.Unlock()})}
func (s *Session) BeginTool()(*ToolCall,error){
    s.mu.Lock();defer s.mu.Unlock();if s.controller==""{return nil,ErrDetached}
    if s.pending>=64{return nil,ErrLimit};s.pending++;return &ToolCall{session:s,owner:s.controller},nil
}
type Snapshot struct{Attachments int;Controller string;Epoch uint64;Finished bool;PendingTools int;RunID string;Cols,Rows int}
func (s *Session) Snapshot()Snapshot{s.mu.Lock();defer s.mu.Unlock();return Snapshot{len(s.clients),s.controller,s.epoch,s.finished,s.pending,s.runID,s.cols,s.rows}}

func (s *Session) Attached(id string)bool{s.mu.Lock();defer s.mu.Unlock();_,ok:=s.clients[id];return ok}
