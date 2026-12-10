//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "bufio"
    "bytes"
    "context"
    "encoding/binary"
    "encoding/base64"
    "encoding/json"
    "errors"
    "io"
    "net"
    "os/exec"
    "path/filepath"
    "strings"
    "sync"
    "syscall"
    "time"
    "unicode/utf8"
)
var ErrPiTurn=errors.New("NATIVE_TURN_FAILED")
var ErrPiTurnTransport=errors.New("NATIVE_TURN_TRANSPORT_FAILED")
var ErrPiTurnProtocol=errors.New("NATIVE_TURN_PROTOCOL_FAILED")
var ErrPiTurnProvider=errors.New("NATIVE_TURN_PROVIDER_FAILED")
var ErrPiTurnIncomplete=errors.New("NATIVE_TURN_INCOMPLETE")
type PiModel struct{Provider string `json:"provider"`;ID string `json:"id"`}
type PiImage struct{Type string `json:"type"`;MIME string `json:"mimeType"`;Data string `json:"data"`}
type PiTurnRequest struct{Images []PiImage `json:"images,omitempty"`;Text string `json:"text"`;Model *PiModel `json:"model,omitempty"`;Catalog string `json:"catalog"`}
type PiTurnResult struct{Text string `json:"text"`;Usage json.RawMessage `json:"usage"`}
type piUIResponse struct{ID string `json:"id"`;Value string `json:"value,omitempty"`;Cancelled bool `json:"cancelled,omitempty"`}
func ValidatePiTurn(r *PiTurnRequest)error{if !validPiTurn(r){return ErrPiTurn};return nil}
func validPiTurn(r *PiTurnRequest)bool{
    if r==nil||len(r.Images)>8||!utf8.ValidString(r.Text)||len(r.Text)>262144||strings.TrimSpace(r.Text)==""||len(r.Catalog)>65536{return false};imageBytes:=0;for _,image:=range r.Images{imageBytes+=len(image.Data);if image.Type!="image"||imageBytes>196608||(image.MIME!="image/png"&&image.MIME!="image/jpeg"&&image.MIME!="image/webp"&&image.MIME!="image/gif"){return false};raw,e:=base64.StdEncoding.DecodeString(image.Data);if e!=nil||len(raw)==0{return false}};if r.Model!=nil&&(r.Model.Provider==""||r.Model.ID==""||len(r.Model.Provider)>256||len(r.Model.ID)>256){return false};var tools []struct{Name string};if json.Unmarshal([]byte(r.Catalog),&tools)!=nil||tools==nil||len(tools)>128{return false};seen:=map[string]bool{};for _,tool:=range tools{if tool.Name==""||len(tool.Name)>64||seen[tool.Name]{return false};seen[tool.Name]=true};return true
}
func(p *IsolatedPolicy)servePiTurn(conn *net.UnixConn,request BrokerRequest,release func())(turnErr error){
    profile,ok:=p.profiles[request.Principal];if !ok||profile.Native.Type!="pi"||!validPiTurn(request.PiTurn)||request.Run!=nil||request.Extension!=nil||request.HistoryImport!=nil||request.External!=nil||request.Task!=nil||request.Before!=nil||request.Cols!=0||request.Rows!=0{return ErrIsolation}
    if _,err:=nativePlanArguments(profile.Native,request.Principal,request.Session,request.Plan);err!=nil{return err};n:=profile.Native;if rootPath(n.Executable,false)!=nil||rootPath(n.PiEntry,false)!=nil||rootPath(n.Bridge,false)!=nil||ownedHome(profile.Home,profile.UID)!=nil||prepareExecutionDirectory(profile,request.Principal,request.Session)!=nil{return ErrIsolation};if request.Plan.ProjectID!=""&&validateProjectDirectory(profile,request.Principal,request.Plan.ProjectID)!=nil{return ErrIsolation}
    entry,releaseRevision,err:=p.acquireRuntime(n,"");if err!=nil{return err};defer releaseRevision()
    ctx,cancel:=context.WithTimeout(context.Background(),10*time.Minute);defer cancel();args:=[]string{entry,"--mode","rpc","--no-extensions","--no-skills","--no-builtin-tools","-e",n.Bridge,"--session",filepath.Join(n.DataRoot,request.Principal,request.Session,"pi.jsonl")};args=append(args,adapter.InstalledSkillArgs(n)...)
    command:=exec.CommandContext(ctx,n.Executable,args...);command.Dir=request.Plan.Directory;command.Env=append(append([]string{},n.Environment...),"AGENUX_TOOLS="+request.PiTurn.Catalog);command.SysProcAttr=&syscall.SysProcAttr{Setsid:true,Credential:&syscall.Credential{Uid:profile.UID,Gid:profile.GID,Groups:[]uint32{},NoSetGroups:false}};command.WaitDelay=time.Second;command.Stderr=io.Discard
    command.Cancel=func()error{if command.Process==nil{return nil};return syscall.Kill(-command.Process.Pid,syscall.SIGKILL)}
    stdin,err:=command.StdinPipe();if err!=nil{return err};stdout,err:=command.StdoutPipe();if err!=nil{stdin.Close();return err};if err=command.Start();err!=nil{stdin.Close();stdout.Close();return err}
    var readerDone chan struct{};var reapOnce sync.Once;reap:=func(){reapOnce.Do(func(){cancel();command.Cancel();stdin.Close();stdout.Close();command.Wait()})};defer func(){reap();release();conn.SetWriteDeadline(time.Now().Add(5*time.Second));writeTaskFrame(conn,map[string]any{"type":"agenux_turn_complete","success":turnErr==nil});conn.Close();if readerDone!=nil{<-readerDone}}();var writeMu sync.Mutex;write:=func(value any)error{writeMu.Lock();defer writeMu.Unlock();return json.NewEncoder(stdin).Encode(value)}
    conn.SetReadDeadline(time.Time{});pending:=map[string]bool{};var mu sync.Mutex;done:=make(chan struct{});readerDone=done;go func(){defer close(done);defer cancel();for{var length uint32;if binary.Read(conn,binary.BigEndian,&length)!=nil||length==0||length>65536{return};data:=make([]byte,length);if _,e:=io.ReadFull(conn,data);e!=nil{return};if bytes.Equal(data,[]byte(`{"cancel":true}`)){return};var reply piUIResponse;decoder:=json.NewDecoder(bytes.NewReader(data));decoder.DisallowUnknownFields();if decoder.Decode(&reply)!=nil||decoder.Decode(new(any))!=io.EOF{return};mu.Lock();exists:=pending[reply.ID];delete(pending,reply.ID);mu.Unlock();if !exists{return};if write(map[string]any{"type":"extension_ui_response","id":reply.ID,"value":reply.Value,"cancelled":reply.Cancelled})!=nil{return}}}();
    prompt:=func()error{return write(map[string]any{"type":"prompt","message":request.PiTurn.Text,"images":request.PiTurn.Images})};modelPending:=request.PiTurn.Model!=nil;if modelPending{err=write(map[string]string{"type":"set_model","provider":request.PiTurn.Model.Provider,"modelId":request.PiTurn.Model.ID})}else{err=prompt()};if err!=nil{return err}
    scanner:=bufio.NewScanner(io.LimitReader(stdout,33554433));scanner.Buffer(make([]byte,4096),1048576);total:=0
    for scanner.Scan(){line:=scanner.Bytes();total+=len(line);if total>33554432||!utf8.Valid(line){return ErrPiTurn};var event struct{Type,Command,ID string;Success bool;Data struct{Disposition string}};if json.Unmarshal(line,&event)!=nil{return ErrPiTurn}
        if event.Type=="extension_ui_request"{mu.Lock();if len(pending)>=64||event.ID==""||len(event.ID)>256||pending[event.ID]{mu.Unlock();return ErrPiTurn};pending[event.ID]=true;mu.Unlock()}
        conn.SetWriteDeadline(time.Now().Add(5*time.Second));if writeTaskFrame(conn,json.RawMessage(line))!=nil{return ErrPiTurn}
        if modelPending&&event.Type=="response"&&event.Command=="set_model"{if !event.Success{return ErrPiTurn};modelPending=false;if prompt()!=nil{return ErrPiTurn}}
        if event.Type=="agent_settled"||event.Type=="response"&&event.Data.Disposition=="handled"{return nil}
    };return ErrPiTurn
}
func RunIsolatedPiTurn(ctx context.Context,socket string,owner identity.Principal,sid string,plan adapter.Plan,request PiTurnRequest,tool func(context.Context,ToolRequest)(ToolResult,error),delta func(string,string)error)(PiTurnResult,error){
    empty:=PiTurnResult{};if !validPiTurn(&request){return empty,ErrPiTurn};conn,err:=connectBroker(ctx,socket);if err!=nil{return empty,err};defer conn.Close();conn.SetDeadline(time.Now().Add(10*time.Minute));var sendMu sync.Mutex;send:=func(value any)error{sendMu.Lock();defer sendMu.Unlock();return writeTaskFrame(conn,value)};done:=make(chan struct{});defer close(done);go func(){select{case <-ctx.Done():conn.SetWriteDeadline(time.Now().Add(time.Second));send(map[string]bool{"cancel":true});conn.SetReadDeadline(time.Now().Add(7*time.Second));case <-done:}}()
    if send(BrokerRequest{Version:1,Operation:"pi-turn",Principal:owner.ID,Session:sid,Plan:plan,PiTurn:&request})!=nil{return empty,ErrPiTurn};var catalog []struct{Name string};json.Unmarshal([]byte(request.Catalog),&catalog);allowed:=map[string]bool{};for _,entry:=range catalog{allowed[entry.Name]=true}
    settled:=false;observed:=&piTaskOutput{cancel:func(){},result:fixedTaskReply{Status:"failed"},usage:map[string]float64{}};total:=0
    for{var size uint32;if binary.Read(conn,binary.BigEndian,&size)!=nil{return empty,ErrPiTurnTransport};if size==0||size>1048576{return empty,ErrPiTurnProtocol};total+=int(size);if total>33554432{return empty,ErrPiTurn};raw:=make([]byte,size);if _,err=io.ReadFull(conn,raw);err!=nil{return empty,ErrPiTurnTransport}
        var event struct{Type,ID,Title,Placeholder string;AssistantMessageEvent struct{Type,Delta string};Success *bool;Data struct{Disposition string}};if json.Unmarshal(raw,&event)!=nil{return empty,ErrPiTurnProtocol}
        if event.Type=="extension_ui_request"{reply:=piUIResponse{ID:event.ID,Cancelled:true};var input ToolRequest;if event.Title=="agenux:clientTool.call"&&json.Unmarshal([]byte(event.Placeholder),&input)==nil&&allowed[input.Name]&&input.Arguments!=nil&&tool!=nil{callCtx,cancel:=context.WithTimeout(ctx,60*time.Second);result,e:=tool(callCtx,input);cancel();if e==nil&&result.Content!=nil{data,_:=json.Marshal(result);if len(data)<=60000{reply.Value=string(data);reply.Cancelled=false}}};if send(reply)!=nil{return empty,ErrPiTurn};continue}
        if delta!=nil{switch event.AssistantMessageEvent.Type{case "thinking_start":if delta("thinking","")!=nil{return empty,ErrPiTurn};case "text_delta":if delta("",event.AssistantMessageEvent.Delta)!=nil{return empty,ErrPiTurn}}}
        if event.Type=="agenux_turn_complete"{if observed.result.Failure!=""{return empty,ErrPiTurnProvider};if !settled||event.Success==nil||!*event.Success||ctx.Err()!=nil||observed.result.Failure!=""{return empty,ErrPiTurnIncomplete};return PiTurnResult{Text:observed.result.Artifact,Usage:observed.result.Usage},nil}
        if !observed.consume(raw){return empty,ErrPiTurnProtocol}
        if event.Type=="response"&&event.Data.Disposition=="handled"{settled=true}
        if event.Type=="agent_settled"{settled=true}
    }
}
