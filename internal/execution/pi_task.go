//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/adapter"
    "reflect"
    "context"
    "encoding/base64"
    "encoding/json"
    "os/exec"
    "syscall"
    "time"
    "agenux-cli/internal/multimedia"
    "agenux-cli/internal/attachment"
)
func validPiTaskProfile(fixed FixedTaskProfile,native adapter.Profile)bool{return adapter.Lookup(native.Type).UsesBridge()&&fixed.Executable==native.Executable&&reflect.DeepEqual(fixed.Args,adapter.PiReportArgs(native.PiEntry))}
func knownProviderFailure(code string)bool{switch code{case "PROVIDER_AUTH_REQUIRED","RATE_LIMITED","PROVIDER_UNAVAILABLE","UNSUPPORTED_INPUT","UNKNOWN":return true};return false}
func piTaskPrompt(ctx context.Context,profile FixedTaskProfile,request *FixedTaskRequest,credential *syscall.Credential)([]byte,error){
    files:=make([]attachment.File,0,len(request.Attachments))
    for _,part:=range request.Attachments{
        var kind,raw string
        if json.Unmarshal(part["mediaType"],&kind)!=nil||json.Unmarshal(part["raw"],&raw)!=nil||!attachment.ValidTaskMedia(kind,raw){return nil,ErrIsolation}
        data,err:=base64.StdEncoding.DecodeString(raw);if err!=nil{return nil,err}
        files=append(files,attachment.File{Metadata:attachment.Metadata{MediaType:kind,Size:len(data),SHA256:attachment.Digest(data)},Data:data})
    }
    modes,err:=multimedia.Resolve([]string{"image/png","application/pdf"},nil,adapter.Lookup("pi").SupportsMedia)
    if err!=nil{return nil,err}
    prepared,err:=modes.Prepare(ctx,files,profile.converter(credential));if err!=nil{return nil,err}
    var dispatch json.RawMessage
    if request.Dispatch!=nil{dispatch,_=json.Marshal(request.Dispatch)}
    return adapter.PiReportInput(request.Text,dispatch,prepared)
}
func runPiTask(parent context.Context,profile FixedTaskProfile,environment []string,request *FixedTaskRequest,credential *syscall.Credential)fixedTaskReply{
    if parent==nil||!validFixedProfile(profile)||profile.Protocol!="pi-rpc"||!validFixedRequest(request){return fixedTaskReply{Status:"rejected"}}
    ctx,cancel:=context.WithTimeout(parent,time.Duration(profile.TimeoutSeconds)*time.Second);defer cancel()
    prompt,err:=piTaskPrompt(ctx,profile,request,credential);if err!=nil{if parent.Err()!=nil{return fixedTaskReply{Status:"canceled"}};return fixedTaskReply{Status:"failed",Failure:"UNSUPPORTED_INPUT",SideEffect:"none"}}
    output:=adapter.NewPiReportDecoder(cancel)
    stderr:=&taskOutput{cancel:cancel};command:=exec.CommandContext(ctx,profile.Executable,profile.Args...);command.Dir=profile.Directory;command.Env=append([]string{},environment...);command.SysProcAttr=&syscall.SysProcAttr{Credential:credential};command.WaitDelay=2*time.Second;command.Stdout=output;command.Stderr=taskWriter{stderr,false}
    input,err:=command.StdinPipe();if err!=nil{return fixedTaskReply{Status:"failed"}}
    if err=command.Start();err!=nil{input.Close();return fixedTaskReply{Status:"failed"}}
    written:=make(chan struct{});go func(){defer close(written);if _,err:=input.Write(prompt);err!=nil{cancel()}}()
    command.Wait();input.Close();<-written
    if parent.Err()!=nil{return fixedTaskReply{Status:"canceled"}}
    result:=output.Result(stderr.overflow)
    return fixedTaskReply{Status:result.Status,SideEffect:"none",Model:result.Model,Artifact:result.Artifact,Usage:result.Usage,Failure:result.Failure}
}
