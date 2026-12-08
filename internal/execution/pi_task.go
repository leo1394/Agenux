//go:build darwin || linux

package execution

import (
    "bytes"
    "agenux-cli/internal/adapter"
    "reflect"
    "context"
    "encoding/base64"
    "encoding/json"
    "math"
    "os/exec"
    "regexp"
    "strings"
    "sync"
    "syscall"
    "time"
    "unicode/utf8"
)
func validPiTaskProfile(fixed FixedTaskProfile,native adapter.Profile)bool{return native.Type=="pi"&&fixed.Executable==native.Executable&&reflect.DeepEqual(fixed.Args,piReportArgs(native.PiEntry))}
func piReportArgs(entry string)[]string{return []string{entry,"--mode","rpc","--no-session","--no-tools","--no-extensions","--no-skills","--no-prompt-templates","--no-context-files"}}
var providerAuth=regexp.MustCompile(`(?i)no (available )?models?|no api key|not authenticated|unauthorized|please (log|sign) in|\b401\b`)
var providerRate=regexp.MustCompile(`(?i)rate.limit|too many requests|\b429\b`)
var providerDown=regexp.MustCompile(`(?i)service unavailable|\b50[234]\b|ECONNRESET|ETIMEDOUT`)
func classifyProvider(detail string)string{if providerAuth.MatchString(detail){return "PROVIDER_AUTH_REQUIRED"};if providerRate.MatchString(detail){return "RATE_LIMITED"};if providerDown.MatchString(detail){return "PROVIDER_UNAVAILABLE"};return "UNKNOWN"}
func knownProviderFailure(code string)bool{switch code{case "PROVIDER_AUTH_REQUIRED","RATE_LIMITED","PROVIDER_UNAVAILABLE","UNSUPPORTED_INPUT","UNKNOWN":return true};return false}
type piTaskOutput struct{mu sync.Mutex;pending []byte;size int;result fixedTaskReply;usage map[string]float64;settled,invalid bool;cancel context.CancelFunc}
func (o *piTaskOutput) Write(data []byte)(int,error){
    o.mu.Lock();defer o.mu.Unlock();if o.settled{return len(data),nil};if o.invalid{return 0,ErrIsolation};if len(data)>4194304-o.size{o.invalid=true;o.cancel();return 0,ErrIsolation};o.size+=len(data);o.pending=append(o.pending,data...)
    for{index:=bytes.IndexByte(o.pending,'\n');if index<0{break};line:=o.pending[:index];o.pending=o.pending[index+1:];if len(line)>262144||!utf8.Valid(line){o.invalid=true;break};if len(bytes.TrimSpace(line))==0{continue};if !o.consume(line){o.invalid=true;break};if o.settled{o.pending=nil;break}}
    if len(o.pending)>262144{o.invalid=true};if o.invalid{o.cancel();return 0,ErrIsolation};return len(data),nil
}
func (o *piTaskOutput) consume(line []byte)bool{
    if o.settled{return true}
    var event struct{Type string `json:"type"`;Success *bool `json:"success"`;Error string `json:"error"`;Message json.RawMessage `json:"message"`}
    if json.Unmarshal(line,&event)!=nil||event.Type==""{return false}
    if event.Type=="response"&&event.Success!=nil&&!*event.Success{o.result.Failure=classifyProvider(event.Error);o.settled=true;o.cancel();return true}
    var message struct{Role string `json:"role"`}
    if event.Type=="message_end"&&json.Unmarshal(event.Message,&message)!=nil{return false}
    if event.Type=="message_end"&&message.Role=="assistant"{
        var m struct{Model string `json:"model"`;StopReason string `json:"stopReason"`;ErrorMessage string `json:"errorMessage"`;Content []struct{Type,Text string} `json:"content"`;Usage map[string]json.RawMessage `json:"usage"`}
        if json.Unmarshal(event.Message,&m)!=nil{return false};if len(m.Model)>256{return false};o.result.Model=m.Model;text:="";for _,part:=range m.Content{if part.Type=="text"{text+=part.Text}};if len(text)>262144{return false};o.result.Artifact=text
        for _,key:=range []string{"input","output","cacheRead","cacheWrite","totalTokens"}{if raw,ok:=m.Usage[key];ok{var value float64;if json.Unmarshal(raw,&value)!=nil{return false};if value<0||math.IsNaN(value)||math.IsInf(value,0)||value>9007199254740991-o.usage[key]{return false};o.usage[key]+=value}}
        if len(o.usage)>0{o.result.Usage,_=json.Marshal(o.usage)}
        if m.StopReason=="error"||m.StopReason=="aborted"{o.result.Failure=classifyProvider(m.ErrorMessage);o.result.Artifact=""}
    }
    if event.Type=="agent_settled"{if o.result.Artifact!=""&&o.result.Failure==""{o.result.Status="completed"};o.settled=true;o.cancel()};return true
}
func piTaskPrompt(ctx context.Context,profile FixedTaskProfile,environment []string,request *FixedTaskRequest,credential *syscall.Credential)([]byte,error){
    images:=[]map[string]string{};documents:=[]string{}
    for _,part:=range request.Attachments{var kind,raw string;json.Unmarshal(part["mediaType"],&kind);json.Unmarshal(part["raw"],&raw)
        if kind=="image/png"{images=append(images,map[string]string{"type":"image","mimeType":kind,"data":raw});continue}
        if profile.PDFExecutable==""{return nil,ErrIsolation};data,err:=base64.StdEncoding.DecodeString(raw);if err!=nil{return nil,ErrIsolation}
        extractCtx,cancel:=context.WithTimeout(ctx,5*time.Second);output:=&taskOutput{limit:65536,cancel:cancel}
        command:=exec.CommandContext(extractCtx,profile.PDFExecutable,"-f","1","-l","16","-enc","UTF-8","-","-");command.Env=append([]string{},environment...);command.Dir=profile.Directory;command.SysProcAttr=&syscall.SysProcAttr{Credential:credential};command.WaitDelay=time.Second;command.Stdin=bytes.NewReader(data);command.Stdout=taskWriter{output,true};command.Stderr=taskWriter{output,false}
        err=command.Run();cancel();if err!=nil||output.overflow||!utf8.Valid(output.stdout.Bytes())||strings.TrimSpace(output.stdout.String())==""{return nil,ErrIsolation};documents=append(documents,output.stdout.String())
    }
    text:=request.Text;if request.Dispatch!=nil{dispatch,_:=json.Marshal(request.Dispatch);text="Dispatch context (time estimate is advisory): "+string(dispatch)+"\n\n"+text}
    prompt:="Prepare a text report for this request.\n"+strings.Join(append([]string{text},documents...),"\n");if len(prompt)>524288{return nil,ErrIsolation}
    raw,err:=json.Marshal(map[string]any{"type":"prompt","message":prompt,"images":images});return append(raw,'\n'),err
}
func runPiTask(parent context.Context,profile FixedTaskProfile,environment []string,request *FixedTaskRequest,credential *syscall.Credential)fixedTaskReply{
    if parent==nil||!validFixedProfile(profile)||profile.Protocol!="pi-rpc"||!validFixedRequest(request){return fixedTaskReply{Status:"rejected"}}
    ctx,cancel:=context.WithTimeout(parent,time.Duration(profile.TimeoutSeconds)*time.Second);defer cancel()
    prompt,err:=piTaskPrompt(ctx,profile,environment,request,credential);if err!=nil{if parent.Err()!=nil{return fixedTaskReply{Status:"canceled"}};return fixedTaskReply{Status:"failed",Failure:"UNSUPPORTED_INPUT",SideEffect:"none"}}
    output:=&piTaskOutput{cancel:cancel,result:fixedTaskReply{Status:"failed",SideEffect:"none"},usage:map[string]float64{}}
    stderr:=&taskOutput{cancel:cancel};command:=exec.CommandContext(ctx,profile.Executable,profile.Args...);command.Dir=profile.Directory;command.Env=append([]string{},environment...);command.SysProcAttr=&syscall.SysProcAttr{Credential:credential};command.WaitDelay=2*time.Second;command.Stdout=output;command.Stderr=taskWriter{stderr,false}
    input,err:=command.StdinPipe();if err!=nil{return fixedTaskReply{Status:"failed"}}
    if err=command.Start();err!=nil{input.Close();return fixedTaskReply{Status:"failed"}}
    written:=make(chan struct{});go func(){defer close(written);if _,err:=input.Write(prompt);err!=nil{cancel()}}()
    command.Wait();input.Close();<-written
    output.mu.Lock();defer output.mu.Unlock();if parent.Err()!=nil{return fixedTaskReply{Status:"canceled"}}
    if output.invalid||stderr.overflow||!output.settled||len(bytes.TrimSpace(output.pending))>0{return fixedTaskReply{Status:"failed",Failure:"UNKNOWN",SideEffect:"none",Usage:output.result.Usage}}
    return output.result
}
