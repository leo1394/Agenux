package task

import (
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/identity"
    "encoding/json"
    "strings"
)
// Message creation, message-ID deduplication and continuation are one ledger
// transaction. A failed validation cannot leave an orphan context or task.
func (l *Ledger) SubmitMessage(p identity.Principal,gid,credential string,raw json.RawMessage)(Task,error){return l.submitMessage(p,gid,credential,raw,nil)}
func (l *Ledger) submitMessage(p identity.Principal,gid,credential string,raw,push json.RawMessage)(Task,error){
    var result Task
    err:=l.change(func(d *document)error{
        g,err:=l.authorize(d,p,gid,credential);if err!=nil{return err}
        if g.Native{return ErrDenied}
        message,text,dispatch,err:=parseMessage(raw,l.media[g.Profile]);if err!=nil{return err};body,_:=json.Marshal(message)
        for _,t:=range d.Tasks{if t.GrantID!=gid{continue};for _,prior:=range t.Messages{if prior.MessageID==message.MessageID{
            saved,_:=json.Marshal(prior);if string(saved)!=string(body)||dispatch!=nil&&!sameDispatch(t.Dispatch,dispatch){return ErrA2AInput};result=t;return nil
        }}}
        if message.TaskID!=""{
            for i:=range d.Tasks{t:=&d.Tasks[i];if t.ID!=message.TaskID||t.GrantID!=gid{continue}
                if t.State!="auth"&&t.State!="input"{if terminalTask(t.State){return ErrA2ATerminal};return ErrA2AInput}
                if message.ContextID!=""&&message.ContextID!=t.ContextID||dispatch!=nil&&!sameDispatch(t.Dispatch,dispatch)||len(t.Messages)>=100||utf16Length(t.Text)+1+utf16Length(text)>65536{return ErrA2AInput}
                if attachmentSize(append(append([]Message(nil),t.Messages...),message))>attachment.MaxEncodedTaskBytes{return ErrA2AInput}
                t.Text+="\n"+text;t.Messages=append(t.Messages,message);t.AttemptID="";t.Failure=nil;t.Usage=nil
                if err=l.event(d,t,"queued","");err!=nil{return err};result=*t;if len(push)>0{_,err=l.addPush(d,gid,result,push);return err};return nil
            };return ErrA2ANotFound
        }
        contextID:=message.ContextID
        if contextID!=""{
            found:=false;for _,t:=range d.Tasks{if t.GrantID==gid&&t.ContextID==contextID{found=true}};if !found{return ErrA2ANotFound}
            // The context is scoped to this grant; only bounded prior text is
            // supplied to the fixed worker. It is never an executable argument.
            prior:=[]string{};for i:=len(d.Tasks)-1;i>=0&&len(prior)<8;i--{t:=d.Tasks[i];if t.GrantID==gid&&t.ContextID==contextID{prior=append(prior,contextHistory(t))}}
            history:="";for i:=len(prior)-1;i>=0;i--{if prior[i]!=""{history+=prior[i]+"\n"}}
            available:=65535-utf16Length(text);if available>0&&history!=""{text=utf16Suffix(history,available)+"\n"+text}
        }else{contextID,err=uuid();if err!=nil{return err}}
        key:="a2a:"+message.MessageID;if utf16Length(key)>200||len(d.Tasks)>=512{return ErrLimit}
        for _,t:=range d.Tasks{if t.GrantID==gid&&t.Key==key{return ErrConflict}}
        id,err:=uuid();if err!=nil{return err};result=Task{ID:id,GrantID:gid,Principal:p.ID,Profile:g.Profile,Key:key,Text:text,SubmissionHash:digest(text),ContextID:contextID,Messages:[]Message{message},Dispatch:dispatch,Created:l.now().UnixMilli()}
        if strings.TrimSpace(text)==""{return ErrA2AInput};if err=l.event(d,&result,"queued","");err!=nil{return err};if l.requireInput[g.Profile]{if err=l.event(d,&result,"input","");err!=nil{return err}};d.Tasks=append(d.Tasks,result);if len(push)>0{_,err=l.addPush(d,gid,result,push);return err};return nil
    });return result,err
}
func terminalTask(state string)bool{return state=="completed"||state=="failed"||state=="canceled"||state=="rejected"}

func utf16Suffix(value string,limit int)string{
    runes:=[]rune(value);used:=0;start:=len(runes)
    for start>0{size:=1;if runes[start-1]>65535{size=2};if used+size>limit{break};used+=size;start--};return string(runes[start:])
}

func contextHistory(t Task)string{
    rows:=[]string{}
    for _,m:=range t.Messages{
        parts:=[]string{};for _,part:=range m.Parts{
            if text,ok:=messageString(part,"text");ok{parts=append(parts,text)
            }else if data,ok:=part["data"];ok{parts=append(parts,string(data))
            }else{parts=append(parts,`""`)}
        };rows=append(rows,m.Role+" "+strings.Join(parts," "))
    }
    if t.State=="completed"{rows=append(rows,"ROLE_AGENT "+t.Artifact)}
    if len(rows)>8{rows=rows[len(rows)-8:]};return strings.Join(rows,"\n")
}

func attachmentSize(messages []Message)int{
    size:=0;for _,m:=range messages{for _,part:=range m.Parts{kind,_:=messageString(part,"mediaType");if attachment.TaskMedia(kind){raw,_:=messageString(part,"raw");size+=len(raw)}}};return size
}
func taskAttachments(t Task)[]map[string]json.RawMessage{
    result:=[]map[string]json.RawMessage{};for _,m:=range t.Messages{for _,part:=range m.Parts{kind,_:=messageString(part,"mediaType");if attachment.TaskMedia(kind){copy:=map[string]json.RawMessage{};for key,value:=range part{copy[key]=append(json.RawMessage(nil),value...)};result=append(result,copy)}}};return result
}
