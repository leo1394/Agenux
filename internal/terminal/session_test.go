package terminal

import (
    "bytes"
    "errors"
    "sync"
    "testing"
    "time"
)

func mode(value string)*string{return &value}
func epoch(value uint64)*uint64{return &value}
func newSession(t *testing.T)*Session{t.Helper();s,err:=New("[]",80,24,0);if err!=nil{t.Fatal(err)};return s}
func attach(t *testing.T,s *Session,id,role string)OpenResult{t.Helper();r,_,err:=s.Attach(id,"[]",OpenParams{Mode:mode(role),Cols:80,Rows:24});if err!=nil{t.Fatal(err)};return r}
func TestConcurrentAcquireHasOneWinner(t *testing.T){
    s:=newSession(t);a:=attach(t,s,"a","view");attach(t,s,"b","view")
    gate:=make(chan struct{});errors:=make(chan error,2)
    for _,id:=range []string{"a","b"}{go func(id string){<-gate;_,_,err:=s.Acquire(id,ControlParams{AttachmentID:id,ExpectedEpoch:epoch(a.Epoch),Takeover:true});errors<-err}(id)}
    close(gate);wins,stale:=0,0
    for i:=0;i<2;i++{err:=<-errors;switch err{case nil:wins++;case ErrStale:stale++;default:t.Fatal(err)}}
    if wins!=1||stale!=1{t.Fatal(wins,stale)}
}
func TestMissingEpochDoesNotAuthorizeEpochZero(t *testing.T){
    s:=newSession(t);attach(t,s,"a","view")
    if _,_,err:=s.Acquire("a",ControlParams{AttachmentID:"a"});err!=ErrStale{t.Fatal(err)}
    if _,_,err:=s.Release("a",ControlParams{AttachmentID:"a"});err!=ErrStale{t.Fatal(err)}
}
func TestOutputCopiesAndEventOrdering(t *testing.T){
    s:=newSession(t);a:=attach(t,s,"a","control");attach(t,s,"b","view")
    data:=[]byte("x");events,err:=s.Output(data);if err!=nil{t.Fatal(err)};data[0]='z'
    resize,err:=s.Resize("a",ControlParams{AttachmentID:"a",Epoch:epoch(a.Epoch)},100,30);if err!=nil{t.Fatal(err)}
    if events[1].Order>=resize[0].Order{t.Fatal("unordered events")}
    replay,_:=s.Read(0);if replay.Frames[0].Data!="eA=="||replay.Frames[1].Data!=""||replay.Frames[1].Cols!=100{t.Fatal(replay)}
    replay.Frames[0].Data="mutated";again,_:=s.Read(0);if again.Frames[0].Data!="eA=="{t.Fatal("replay aliases state")}
}
func TestToolCompletionIsIdempotentAndBoundToOldOwner(t *testing.T){
    s:=newSession(t);attach(t,s,"a","control");attach(t,s,"b","view")
    call,err:=s.BeginTool();if err!=nil{t.Fatal(err)};s.Detach("a")
    if call.AttachmentID()!="a"{t.Fatal("tool transferred")}
    if _,_,err=s.Acquire("b",ControlParams{AttachmentID:"b",ExpectedEpoch:epoch(s.Snapshot().Epoch)});err!=ErrInFlight{t.Fatal(err)}
    var group sync.WaitGroup;for i:=0;i<10;i++{group.Add(1);go func(){defer group.Done();call.Complete()}()};group.Wait()
    if s.Snapshot().PendingTools!=0{t.Fatal("double completion")}
    if _,_,err=s.Acquire("b",ControlParams{AttachmentID:"b",ExpectedEpoch:epoch(s.Snapshot().Epoch)});err!=nil{t.Fatal(err)}
}
func TestLegacyAttachmentAndInputValidation(t *testing.T){
    s:=newSession(t);_,_,err:=s.Attach("legacy","[]",OpenParams{Cols:80,Rows:24});if err!=nil{t.Fatal(err)}
    if _,_,err=s.Attach("other","[]",OpenParams{Cols:80,Rows:24});err==nil{t.Fatal("second legacy controller")}
    for _,data:=range []string{"x","eA==\n","____","a==="," eA=="}{if err=s.WriteInput("legacy",ControlParams{},data,&bytes.Buffer{});err!=ErrInput{t.Fatal("invalid input",err)}}
    var output bytes.Buffer;if err:=s.WriteInput("legacy",ControlParams{},"",&output);err!=nil||output.Len()!=0{t.Fatal(err)}
    events:=s.Exit(0,"");if len(events)!=1||events[0].ExitReason!="process-exited"{t.Fatal(events)}
    if len(s.Exit(1,""))!=0||len(s.MarkReady())!=0{t.Fatal("duplicate exit/late ready")}
    if _,_,err=s.Attach("new","[]",OpenParams{Cols:80,Rows:24});err!=ErrNotFound{t.Fatal(err)}
}

type gatedWriter struct{entered chan struct{};release chan struct{}}
func (w *gatedWriter) Write(data []byte)(int,error){close(w.entered);<-w.release;return len(data),nil}
func TestTakeoverCannotPassAnAuthorizedWrite(t *testing.T){
    s:=newSession(t);a:=attach(t,s,"a","control");attach(t,s,"b","view")
    writer:=&gatedWriter{entered:make(chan struct{}),release:make(chan struct{})}
    written:=make(chan error,1);go func(){written<-s.WriteInput("a",ControlParams{AttachmentID:"a",Epoch:epoch(a.Epoch)},"eA==",writer)}()
    <-writer.entered
    taken:=make(chan error,1);started:=make(chan struct{})
    go func(){close(started);_,_,err:=s.Acquire("b",ControlParams{AttachmentID:"b",ExpectedEpoch:epoch(a.Epoch),Takeover:true});taken<-err}();<-started
    select{case err:=<-taken:close(writer.release);<-written;t.Fatal("takeover overtook write",err);case <-time.After(50*time.Millisecond):}
    close(writer.release);if err:=<-written;err!=nil{t.Fatal(err)};if err:=<-taken;err!=nil{t.Fatal(err)}
}

type failedResize struct{}
func (failedResize) Resize(int,int)error{return ErrClosedFixture}
var ErrClosedFixture=errors.New("fixture closed")
func TestFailedResizeDoesNotPublishGeometry(t *testing.T){
    s:=newSession(t);a:=attach(t,s,"a","control")
    events,err:=s.ResizePTY("a",ControlParams{AttachmentID:"a",Epoch:epoch(a.Epoch)},100,30,failedResize{})
    if err!=ErrClosedFixture||len(events)!=0{t.Fatal(events,err)}
    if snap:=s.Snapshot();snap.Cols!=80||snap.Rows!=24{t.Fatal("failed ioctl changed geometry")}
    if replay,_:=s.Read(0);len(replay.Frames)!=0{t.Fatal("failed ioctl emitted frame")}
}

func TestFailedAttachResizeDoesNotGrantAuthority(t *testing.T){
    s,err:=New("[]",80,24,0);if err!=nil{t.Fatal(err)};mode:="control"
    _,events,err:=s.AttachPTY("a","[]",OpenParams{Mode:&mode,Cols:100,Rows:30},failedResize{})
    if err!=ErrClosedFixture||len(events)!=0{t.Fatal(events,err)}
    if snap:=s.Snapshot();snap.Attachments!=0||snap.Epoch!=0||snap.Cols!=80||snap.Rows!=24{t.Fatal(snap)}
    // View dimensions must not invoke a resize, even on a device whose resize
    // operation fails. The authoritative geometry belongs to the controller.
    mode="view";result,_,err:=s.AttachPTY("b","[]",OpenParams{Mode:&mode,Cols:100,Rows:30},failedResize{})
    if err!=nil||result.Cols!=80||result.Rows!=24{t.Fatal(result,err)}
}
