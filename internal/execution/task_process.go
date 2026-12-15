//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/platform"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/adapter"
    "reflect"
    "agenux-cli/internal/task"
    "bytes"
    "context"
    "encoding/json"
    "io"
    "os"
    "os/exec"
    "path/filepath"
    "regexp"
    "strings"
    "sync"
    "syscall"
    "time"
    "unicode/utf8"
)

type FixedTaskProfile struct{
    Name string `json:"name"`
    Executable string `json:"executable"`
    Args []string `json:"args"`
    Directory string `json:"cwd"`
    Protocol string `json:"protocol"`
    TimeoutSeconds int `json:"timeoutSeconds"`
    PDFExecutable string `json:"pdfExecutable,omitempty"`
}
type FixedTaskRequest struct{
    Profile string `json:"profile"`
    TaskID string `json:"taskId"`
    AttemptID string `json:"attemptId"`
    Text string `json:"text"`
    MessageID string `json:"messageId,omitempty"`
    Dispatch *task.Dispatch `json:"dispatchContext,omitempty"`
    Attachments []map[string]json.RawMessage `json:"attachments,omitempty"`
}
type fixedTaskReply struct{Status string `json:"status"`;Artifact string `json:"artifact,omitempty"`;Parts json.RawMessage `json:"parts,omitempty"`;ReplyMode string `json:"replyMode,omitempty"`;Usage json.RawMessage `json:"usage,omitempty"`;Model string `json:"model,omitempty"`;Failure string `json:"failure,omitempty"`;SideEffect string `json:"sideEffect,omitempty"`}
var fixedTaskName=regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
func validFixedProfile(p FixedTaskProfile)bool{
    if p.Protocol=="native"{
        return fixedTaskName.MatchString(p.Name)&&p.Executable==""&&p.Directory==""&&len(p.Args)==0&&p.PDFExecutable==""&&p.TimeoutSeconds==0
    }
    if !fixedTaskName.MatchString(p.Name)||p.TimeoutSeconds<1||p.TimeoutSeconds>600||(p.Protocol!="text"&&p.Protocol!="json"&&p.Protocol!="pi-rpc")||len(p.Args)>128{return false}
    for _,path:=range []string{p.Executable,p.Directory}{if !filepath.IsAbs(path)||filepath.Clean(path)!=path||strings.ContainsRune(path,0){return false}}
    if p.PDFExecutable!=""&&(p.Protocol!="pi-rpc"||!filepath.IsAbs(p.PDFExecutable)||filepath.Clean(p.PDFExecutable)!=p.PDFExecutable||strings.ContainsRune(p.PDFExecutable,0)){return false}
    size:=0;for _,arg:=range p.Args{size+=len(arg);if strings.ContainsRune(arg,0)||!utf8.ValidString(arg){return false}};return size<=32768
}
func validFixedRequest(r *FixedTaskRequest)bool{
    if r==nil||!fixedTaskName.MatchString(r.Profile)||!identity.ValidPrincipalID(r.TaskID)||!identity.ValidPrincipalID(r.AttemptID)||!utf8.ValidString(r.Text)||strings.TrimSpace(r.Text)==""||len(r.Text)>262144||len(r.MessageID)>512{return false}
    units:=0;for _,c:=range r.Text{units++;if c>65535{units++}};if units>65536{return false}
    if r.Dispatch!=nil{raw,err:=json.Marshal(r.Dispatch);if err!=nil{return false};if _,err=task.ParseDispatch(raw);err!=nil{return false}}
    if len(r.Attachments)>256{return false};total:=0
    for _,part:=range r.Attachments{
        for key:=range part{switch key{case "raw","mediaType","filename","metadata":default:return false}}
        var kind,value string;if json.Unmarshal(part["mediaType"],&kind)!=nil||json.Unmarshal(part["raw"],&value)!=nil{return false}
        if !attachment.ValidTaskMedia(kind,value){return false};total+=len(value)
    };return total<=attachment.MaxEncodedTaskBytes
}
func (p *IsolatedPolicy) runTask(ctx context.Context,request BrokerRequest)fixedTaskReply{
    rejected:=fixedTaskReply{Status:"rejected"}
    if os.Geteuid()!=0||p==nil||request.Task==nil||request.Session!=request.Task.TaskID||!validFixedRequest(request.Task)||request.Run!=nil||request.Cols!=0||request.Rows!=0{return rejected}
    if !reflect.DeepEqual(request.Plan,adapter.Plan{}){return rejected}
    profile,ok:=p.profiles[request.Principal];if !ok{return rejected}
    profile,err:=profile.fixedExecutor();if err!=nil{return rejected}
    for _,fixed:=range profile.Tasks{if fixed.Name==request.Task.Profile{
        if fixed.Protocol=="native"||!validFixedProfile(fixed)||platform.RootPath(fixed.Executable,false)!=nil||platform.RootPath(fixed.Directory,true)!=nil||profile.validateHome()!=nil{return rejected}
        credential:=profile.credential()
        if fixed.Protocol=="pi-rpc"{
            if !validPiTaskProfile(fixed,profile.Native)||platform.RootPath(profile.Native.PiEntry,false)!=nil{return rejected}
            if fixed.PDFExecutable!=""&&platform.RootPath(fixed.PDFExecutable,false)!=nil{return rejected}
            entry,releaseRevision,err:=p.acquireRuntime(profile.Native,request.Principal+":"+request.Task.TaskID);if err!=nil{return rejected};defer releaseRevision()
            fixed.Args=append([]string(nil),fixed.Args...);fixed.Args[0]=entry
            return runPiTask(ctx,fixed,profile.Native.Environment,request.Task,credential)
        }
        return runFixedTask(ctx,fixed,profile.Native.Environment,request.Task,credential)
    }};return rejected
}
// Output uses one shared budget across stdout and stderr. Stderr is never
// returned to the controller. Cancellation reaps the exact child; this does not
// claim containment of descendants that deliberately leave the process tree.
type taskOutput struct{mu sync.Mutex;stdout bytes.Buffer;size,limit int;overflow bool;cancel context.CancelFunc}
type taskWriter struct{output *taskOutput;stdout bool}
func (w taskWriter) Write(data []byte)(int,error){
    o:=w.output;o.mu.Lock();defer o.mu.Unlock();if o.overflow{return 0,ErrIsolation}
    limit:=o.limit;if limit==0{limit=262144}
    if len(data)>limit-o.size{o.overflow=true;o.cancel();return 0,ErrIsolation};o.size+=len(data)
    if w.stdout{o.stdout.Write(data)};return len(data),nil
}
func runFixedTask(parent context.Context,profile FixedTaskProfile,environment []string,request *FixedTaskRequest,credential *syscall.Credential)fixedTaskReply{
    if parent==nil||!validFixedProfile(profile)||!validFixedRequest(request){return fixedTaskReply{Status:"rejected"}}
    ctx,cancel:=context.WithTimeout(parent,time.Duration(profile.TimeoutSeconds)*time.Second);defer cancel()
    input,err:=json.Marshal(request);if err!=nil||len(input)>524288{return fixedTaskReply{Status:"rejected"}}
    output:=&taskOutput{cancel:cancel};command:=exec.CommandContext(ctx,profile.Executable,profile.Args...);command.Dir=profile.Directory;command.Env=append([]string{},environment...)
    if request.Dispatch!=nil{value,_:=json.Marshal(request.Dispatch);command.Env=append(command.Env,"AGENUX_DISPATCH_CONTEXT="+string(value))}
    command.SysProcAttr=&syscall.SysProcAttr{Credential:credential,Setpgid:true};command.Cancel=func()error{return syscall.Kill(-command.Process.Pid,syscall.SIGKILL)};command.WaitDelay=2*time.Second
    if profile.Protocol=="json"{command.Stdin=bytes.NewReader(input)}
    command.Stdout=taskWriter{output,true};command.Stderr=taskWriter{output,false}
    err=command.Run();output.mu.Lock();defer output.mu.Unlock()
    if parent.Err()!=nil{return fixedTaskReply{Status:"canceled"}}
    if err!=nil||ctx.Err()!=nil||output.overflow{return fixedTaskReply{Status:"failed"}}
    data:=output.stdout.Bytes();if !utf8.Valid(data){return fixedTaskReply{Status:"failed"}}
    if profile.Protocol=="text"{return fixedTaskReply{Status:"completed",Artifact:string(data)}}
    var parsed struct{Parts json.RawMessage `json:"parts"`;ReplyMode string `json:"replyMode"`;Usage json.RawMessage `json:"usage"`}
    decoder:=json.NewDecoder(bytes.NewReader(data));if decoder.Decode(&parsed)!=nil||decoder.Decode(new(any))!=io.EOF||len(parsed.Parts)==0||string(parsed.Parts)=="null"{return fixedTaskReply{Status:"failed"}}
    var parts []map[string]json.RawMessage;if json.Unmarshal(parsed.Parts,&parts)!=nil{return fixedTaskReply{Status:"failed"}};text:=""
    for _,part:=range parts{if raw,ok:=part["text"];ok{var value string;if json.Unmarshal(raw,&value)!=nil{return fixedTaskReply{Status:"failed"}};text+=value}}
    if task.ValidateResult(text,parsed.Parts,parsed.ReplyMode)!=nil||!validTaskUsage(parsed.Usage){return fixedTaskReply{Status:"failed"}}
    return fixedTaskReply{Status:"completed",Artifact:text,Parts:parsed.Parts,ReplyMode:parsed.ReplyMode,Usage:parsed.Usage}
}
func validTaskUsage(raw json.RawMessage)bool{
    if len(raw)==0||string(raw)=="null"{return true};if len(raw)>16384{return false};var usage map[string]json.RawMessage;return json.Unmarshal(raw,&usage)==nil&&usage!=nil
}
