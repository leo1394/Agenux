//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/platform"
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "bytes"
    "context"
    "encoding/binary"
    "encoding/json"
    "io"
    "net"
    "os/exec"
    "sync"
    "syscall"
    "time"
)
var ErrPiTurn=adapter.ErrTurn
var ErrPiTurnTransport=adapter.ErrTurnTransport
var ErrPiTurnProtocol=adapter.ErrTurnProtocol
var ErrPiTurnProvider=adapter.ErrTurnProvider
var ErrPiTurnIncomplete=adapter.ErrTurnIncomplete
type PiModel = adapter.TurnModel
type PiImage = adapter.TurnImage
type PiTurnRequest = adapter.TurnRequest
type PiTurnResult = adapter.TurnResult
type piUIResponse = adapter.PiUIResponse
func ValidatePiTurn(r *PiTurnRequest)error{return adapter.ValidateTurn(r)}
func validPiTurn(r *PiTurnRequest)bool{return adapter.ValidateTurn(r)==nil}
func(p *IsolatedPolicy)servePiTurn(conn *net.UnixConn,request BrokerRequest,release func())(turnErr error){
    profile,ok:=p.profiles[request.Principal];if !ok||!adapter.Lookup(profile.Native.Type).UsesBridge()||!validPiTurn(request.PiTurn)||request.Run!=nil||request.Extension!=nil||request.HistoryImport!=nil||request.External!=nil||request.Task!=nil||request.Before!=nil||request.Cols!=0||request.Rows!=0{return ErrIsolation}
    if _,err:=nativePlanArguments(profile.Native,request.Principal,request.Session,request.Plan);err!=nil{return err};n:=profile.Native;if platform.RootPath(n.Executable,false)!=nil||platform.RootPath(n.PiEntry,false)!=nil||platform.RootPath(n.Bridge,false)!=nil||profile.validateHome()!=nil||prepareExecutionDirectory(profile,request.Principal,request.Session)!=nil{return ErrIsolation};if request.Plan.ProjectID!=""&&validateProjectDirectory(profile,request.Principal,request.Plan.ProjectID)!=nil{return ErrIsolation}
    entry,releaseRevision,err:=p.acquireRuntime(n,"");if err!=nil{return err};defer releaseRevision()
    ctx,cancel:=context.WithTimeout(context.Background(),10*time.Minute);defer cancel();args:=adapter.PiTurnArgs(n,entry,request.Principal,request.Session)
    command:=exec.CommandContext(ctx,n.Executable,args...);command.Dir=request.Plan.Directory;command.Env=append(append([]string{},n.Environment...),"AGENUX_TOOLS="+request.PiTurn.Catalog);command.SysProcAttr=&syscall.SysProcAttr{Setsid:true,Credential:profile.credential()};command.WaitDelay=time.Second;command.Stderr=io.Discard
    command.Cancel=func()error{if command.Process==nil{return nil};return syscall.Kill(-command.Process.Pid,syscall.SIGKILL)}
    stdin,err:=command.StdinPipe();if err!=nil{return err};stdout,err:=command.StdoutPipe();if err!=nil{stdin.Close();return err};if err=command.Start();err!=nil{stdin.Close();stdout.Close();return err}
    var readerDone chan struct{};var reapOnce sync.Once;reap:=func(){reapOnce.Do(func(){cancel();command.Cancel();stdin.Close();stdout.Close();command.Wait()})};defer func(){reap();release();conn.SetWriteDeadline(time.Now().Add(5*time.Second));writeTaskFrame(conn,map[string]any{"type":"agenux_turn_complete","success":turnErr==nil});conn.Close();if readerDone!=nil{<-readerDone}}();var writeMu sync.Mutex;write:=func(value any)error{writeMu.Lock();defer writeMu.Unlock();return json.NewEncoder(stdin).Encode(value)}
    conn.SetReadDeadline(time.Time{});pending:=map[string]bool{};var mu sync.Mutex;done:=make(chan struct{});readerDone=done;go func(){defer close(done);defer cancel();for{var length uint32;if binary.Read(conn,binary.BigEndian,&length)!=nil||length==0||length>65536{return};data:=make([]byte,length);if _,e:=io.ReadFull(conn,data);e!=nil{return};if bytes.Equal(data,[]byte(`{"cancel":true}`)){return};var reply piUIResponse;decoder:=json.NewDecoder(bytes.NewReader(data));decoder.DisallowUnknownFields();if decoder.Decode(&reply)!=nil||decoder.Decode(new(any))!=io.EOF{return};mu.Lock();exists:=pending[reply.ID];delete(pending,reply.ID);mu.Unlock();if !exists{return};if write(map[string]any{"type":"extension_ui_response","id":reply.ID,"value":reply.Value,"cancelled":reply.Cancelled})!=nil{return}}}();
    return adapter.RunPiRPC(request.PiTurn,stdout,write,func(kind,id string,line []byte)error{
        if kind=="extension_ui_request"{mu.Lock();if len(pending)>=64||id==""||len(id)>256||pending[id]{mu.Unlock();return ErrPiTurn};pending[id]=true;mu.Unlock()}
        conn.SetWriteDeadline(time.Now().Add(5*time.Second));if writeTaskFrame(conn,json.RawMessage(line))!=nil{return ErrPiTurn}
        return nil
    })
}
func RunIsolatedPiTurn(ctx context.Context,socket string,owner identity.Principal,sid string,plan adapter.Plan,request PiTurnRequest,tool func(context.Context,ToolRequest)(ToolResult,error),delta func(string,string)error)(PiTurnResult,error){
    empty:=PiTurnResult{};if !validPiTurn(&request){return empty,ErrPiTurn};conn,err:=connectBroker(ctx,socket);if err!=nil{return empty,err};defer conn.Close();conn.SetDeadline(time.Now().Add(10*time.Minute));var sendMu sync.Mutex;send:=func(value any)error{sendMu.Lock();defer sendMu.Unlock();return writeTaskFrame(conn,value)};done:=make(chan struct{});defer close(done);go func(){select{case <-ctx.Done():conn.SetWriteDeadline(time.Now().Add(time.Second));send(map[string]bool{"cancel":true});conn.SetReadDeadline(time.Now().Add(7*time.Second));case <-done:}}()
    if send(BrokerRequest{Delegation:nativeRoute(ctx),Version:1,Operation:"pi-turn",Principal:owner.ID,Session:sid,Plan:plan,PiTurn:&request})!=nil{return empty,ErrPiTurn}
    total:=0
    return adapter.ReadPiTurn(ctx,request,func()([]byte,error){
        var size uint32;if binary.Read(conn,binary.BigEndian,&size)!=nil{return nil,ErrPiTurnTransport};if size==0||size>1048576{return nil,ErrPiTurnProtocol};total+=int(size);if total>33554432{return nil,ErrPiTurn};raw:=make([]byte,size);if _,err=io.ReadFull(conn,raw);err!=nil{return nil,ErrPiTurnTransport}
        return raw,nil
    },send,tool,delta)
}
