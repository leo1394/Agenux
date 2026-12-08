package task

import (
    "agenux-cli/internal/identity"
    "strings"
    "encoding/json"
    "unicode/utf8"
)

func validTask(t Task)bool{
    if !validResult(t.ResultParts,t.ReplyMode)||(t.State!="completed"&&(len(t.ResultParts)>0&&string(t.ResultParts)!="null"||t.ReplyMode!="")){return false}
    if len(t.SubmissionHash)!=64||len(t.Messages)>100{return false}
    seenMessages:=map[string]bool{};for _,m:=range t.Messages{raw,_:=json.Marshal(m);if _,_,_,err:=parseMessage(raw,map[string]bool{"image/png":true,"application/pdf":true});err!=nil||seenMessages[m.MessageID]{return false};seenMessages[m.MessageID]=true}
    if attachmentSize(t.Messages)>349528{return false}
    if len(t.Messages)>0&&t.ContextID==""{return false}
    if !validUsage(t.Usage)||len(t.Model)>256||!utf8.ValidString(t.Model){return false}
    if t.Dispatch!=nil{raw,err:=json.Marshal(t.Dispatch);if err!=nil{return false};parsed,err:=ParseDispatch(raw);if err!=nil||!sameDispatch(t.Dispatch,parsed){return false}}
    if t.Created<=0||t.Key==""||utf16Length(t.Key)>200||!utf8.ValidString(t.Key)||utf16Length(t.Text)>65536||!utf8.ValidString(t.Text)||strings.TrimSpace(t.Text)==""||len(t.Artifact)>262144||!utf8.ValidString(t.Artifact){return false}
    if t.State!="completed"&&t.Artifact!=""{return false}
    if len(t.Events)<1||len(t.Events)>128||t.Events[0].State!="queued"||t.Events[0].AttemptID!=""||t.Events[0].Reason!=""{return false}
    if t.AttemptID!=""&&!identity.ValidPrincipalID(t.AttemptID){return false}
    previous:="";currentAttempt:="";attempts:=map[string]bool{};var at int64
    for i,e:=range t.Events{
        if !validUsage(e.Usage)||e.At<at||e.At<t.Created{return false};at=e.At
        if i==0{previous=e.State;continue}
        switch previous{
        case "queued":if e.State!="working"&&e.State!="canceled"&&e.State!="input"{return false}
        case "working":if e.State!="completed"&&e.State!="failed"&&e.State!="canceled"&&e.State!="auth"&&e.State!="working"{return false}
        case "auth","input":if e.State!="canceled"&&e.State!="queued"{return false}
        default:return false
        }
        if e.State=="queued"{if e.AttemptID!=""{return false};currentAttempt=""
        }else if e.State=="working"&&previous=="queued"{if !identity.ValidPrincipalID(e.AttemptID)||attempts[e.AttemptID]{return false};currentAttempt=e.AttemptID;attempts[currentAttempt]=true
        }else if e.AttemptID!=currentAttempt{return false}
        previous=e.State
    }
    if t.AttemptID!=currentAttempt{return false}
    if t.State=="queued"||t.State=="input"{return t.AttemptID==""&&t.Failure==nil}
    if t.State=="working"||t.State=="completed"{if t.AttemptID==""||t.Failure!=nil{return false}}
    if t.State=="failed"||t.State=="canceled"||t.State=="auth"{
        f:=t.Failure;if f==nil||f.AttemptID!=t.AttemptID||(f.SideEffect!="none"&&f.SideEffect!="unknown"){return false}
        expected:=reason(f.Code,f.AttemptID,f.SideEffect)
        if f.Code!=expected.Code||f.OperatorAction!=expected.OperatorAction||f.Retryable!=expected.Retryable||f.RetryAfter!=nil{return false}
        if t.State=="failed"&&t.AttemptID==""{return false}
    }
    return true
}
