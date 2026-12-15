package adapter

import (
    "bytes"
    "context"
    "encoding/json"
    "math"
    "path/filepath"
    "regexp"
    "sync"
    "unicode/utf8"
)

func PiTurnArgs(n Profile,entry,principal,sid string)[]string{
    args:=[]string{entry,"--mode","rpc","--no-extensions","--no-skills","--no-builtin-tools","-e",n.Bridge,"--session",filepath.Join(n.DataRoot,principal,sid,"pi.jsonl")}
    return append(args,InstalledSkillArgs(n)...)
}

func PiComposerArgs(entry string,skills []string)[]string{
    args:=[]string{entry,"--mode","rpc","--no-session","--no-extensions","--no-skills","--no-builtin-tools"}
    for _,path:=range skills{args=append(args,"--skill",path)}
    return args
}

func PiProbeArgs(entry,bridge,history string)[]string{
    return []string{entry,"--mode","rpc","--no-extensions","--no-skills","-e",bridge,"--session",history}
}

type PiReport struct{
    Status,Artifact,Model,Failure string
    Usage json.RawMessage
}

func NewPiReportDecoder(cancel context.CancelFunc)*piTaskOutput{
    return &piTaskOutput{cancel:cancel,result:PiReport{Status:"failed"},usage:map[string]float64{}}
}

func(o *piTaskOutput)Result(overflow bool)PiReport{
    o.mu.Lock();defer o.mu.Unlock()
    if o.invalid||overflow||!o.settled||len(bytes.TrimSpace(o.pending))>0{return PiReport{Status:"failed",Failure:"UNKNOWN",Usage:o.result.Usage}}
    return o.result
}

func PiReportArgs(entry string)[]string{return []string{entry,"--mode","rpc","--no-session","--no-tools","--no-extensions","--no-skills","--no-prompt-templates","--no-context-files"}}
var providerAuth=regexp.MustCompile(`(?i)no (available )?models?|no api key|not authenticated|unauthorized|please (log|sign) in|\b401\b`)
var providerRate=regexp.MustCompile(`(?i)rate.limit|too many requests|\b429\b`)
var providerDown=regexp.MustCompile(`(?i)service unavailable|\b50[234]\b|ECONNRESET|ETIMEDOUT`)
func classifyProvider(detail string)string{if providerAuth.MatchString(detail){return "PROVIDER_AUTH_REQUIRED"};if providerRate.MatchString(detail){return "RATE_LIMITED"};if providerDown.MatchString(detail){return "PROVIDER_UNAVAILABLE"};return "UNKNOWN"}
type piTaskOutput struct{mu sync.Mutex;pending []byte;size int;result PiReport;usage map[string]float64;settled,invalid bool;cancel context.CancelFunc}
func (o *piTaskOutput) Write(data []byte)(int,error){
    o.mu.Lock();defer o.mu.Unlock();if o.settled{return len(data),nil};if o.invalid{return 0,ErrProfile};if len(data)>4194304-o.size{o.invalid=true;o.cancel();return 0,ErrProfile};o.size+=len(data);o.pending=append(o.pending,data...)
    for{index:=bytes.IndexByte(o.pending,'\n');if index<0{break};line:=o.pending[:index];o.pending=o.pending[index+1:];if len(line)>262144||!utf8.Valid(line){o.invalid=true;break};if len(bytes.TrimSpace(line))==0{continue};if !o.consume(line){o.invalid=true;break};if o.settled{o.pending=nil;break}}
    if len(o.pending)>262144{o.invalid=true};if o.invalid{o.cancel();return 0,ErrProfile};return len(data),nil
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
