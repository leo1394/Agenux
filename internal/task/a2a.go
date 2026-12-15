package task

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/store"
    "context"
    "encoding/base64"
    "encoding/json"
    "sort"
    "strings"
    "time"
)
var wireStates=map[string]string{"queued":"SUBMITTED","working":"WORKING","completed":"COMPLETED","failed":"FAILED","canceled":"CANCELED","input":"INPUT_REQUIRED","auth":"AUTH_REQUIRED","rejected":"REJECTED"}
func wireTime(ms int64)string{return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05.000Z")}
func a2aString(p map[string]json.RawMessage,key string)string{var value string;json.Unmarshal(p[key],&value);return value}
func a2aInteger(p map[string]json.RawMessage,key string,fallback,min,max int)(int,error){value:=fallback;if raw:=p[key];len(raw)>0{if string(raw)=="null"||json.Unmarshal(raw,&value)!=nil{return 0,ErrA2AInput}};if value<min||value>max{return 0,ErrA2AInput};return value,nil}
func a2aBool(p map[string]json.RawMessage,key string,fallback bool)(bool,error){value:=fallback;if raw:=p[key];len(raw)>0{if string(raw)=="null"||json.Unmarshal(raw,&value)!=nil{return false,ErrA2AInput}};return value,nil}
func taskContext(t Task)string{if t.ContextID!=""{return t.ContextID};return t.ID}
func a2aArtifact(t Task)map[string]any{
    var parts any=[]any{map[string]string{"text":t.Artifact,"mediaType":"text/plain"}};hash:=digest(t.Artifact)
    if len(t.ResultParts)>0&&string(t.ResultParts)!="null"{parts=t.ResultParts;hash=digest(string(t.ResultParts))}
    metadata:=map[string]string{"sha256":hash}
    if t.NativeRun!=""{metadata["a2x.resultSource"]="controller"}
    return map[string]any{"artifactId":t.ID+"-result","name":"report.txt","parts":parts,"metadata":metadata}
}
func (l *Ledger) wireTask(d document,t Task,p map[string]json.RawMessage)(map[string]any,error){
    include,err:=a2aBool(p,"includeArtifacts",true);if err!=nil{return nil,err};historyLength,err:=a2aInteger(p,"historyLength",100,0,100000);if err!=nil{return nil,err}
    metadata:=map[string]any{"usage":t.Usage,"model":nil};if t.Model!=""{metadata["model"]=t.Model};if t.Dispatch!=nil{metadata["a2x.dispatchContext"]=t.Dispatch};if t.Failure!=nil{metadata["a2x.failure"]=l.view(d,t)["failure"]}
    if t.NativeRun!=""{metadata["a2x.resultSource"]="controller";metadata["a2x.runId"]=t.NativeRun}
    last:=statusEvents(t)[len(statusEvents(t))-1];status:=map[string]any{"state":"TASK_STATE_"+wireStates[t.State],"timestamp":wireTime(last.At)}
    if t.State=="completed"&&t.ReplyMode=="message"{metadata["a2x.replyMode"]="message";status["message"]=map[string]any{"messageId":t.ID+"-answer","contextId":taskContext(t),"role":"ROLE_AGENT","parts":a2aArtifact(t)["parts"]}}
    if t.State=="auth"{status["message"]=map[string]any{"messageId":t.ID+"-error","role":"ROLE_AGENT","parts":[]any{map[string]string{"text":"Provider login required on execution host"}}}}
    if t.State=="input"{status["message"]=map[string]any{"messageId":t.ID+"-input","role":"ROLE_AGENT","parts":[]any{map[string]string{"text":"Additional input required"}}}}
    result:=map[string]any{"id":t.ID,"contextId":taskContext(t),"status":status,"metadata":metadata}
    if t.State=="completed"&&include{result["artifacts"]=[]any{a2aArtifact(t)}}
    if historyLength>0{history:=[]any{};for _,m:=range t.Messages{history=append(history,m)};if t.State=="completed"{history=append(history,map[string]any{"messageId":t.ID+"-answer","taskId":t.ID,"contextId":taskContext(t),"role":"ROLE_AGENT","parts":a2aArtifact(t)["parts"]})};if len(history)>historyLength{history=history[len(history)-historyLength:]};result["history"]=history}
    return result,nil
}
func (l *Ledger) A2A(ctx context.Context,p identity.Principal,gid,credential,method string,args map[string]json.RawMessage)(any,error){
    if ctx==nil{return nil,ErrRequest};if err:=ctx.Err();err!=nil{return nil,err}
    for _,key:=range []string{"id","taskId","contextId","status","statusTimestampAfter","pageToken"}{if raw,ok:=args[key];ok{var value string;if string(raw)=="null"||json.Unmarshal(raw,&value)!=nil{return nil,ErrA2AInput}}}
    if raw:=args["tenant"];len(raw)>0&&string(raw)!="null"&&string(raw)!=`""`{return nil,ErrA2AInput}
    if method=="SendMessage"||method=="SendStreamingMessage"{
        config:=map[string]json.RawMessage{};if raw:=args["configuration"];len(raw)>0{if json.Unmarshal(raw,&config)!=nil||config==nil{return nil,ErrA2AInput}}
        if raw:=config["acceptedOutputModes"];len(raw)>0{var modes []string;if json.Unmarshal(raw,&modes)!=nil{return nil,ErrA2AInput};if len(modes)>0{supported:=false;for _,mode:=range modes{if mode=="text/plain"{supported=true}};if !supported{return nil,ErrA2AContent}}}
        immediate,err:=a2aBool(config,"returnImmediately",false);if err!=nil{return nil,err}
        if _,err=a2aInteger(config,"historyLength",100,0,100000);err!=nil{return nil,err};if _,err=a2aBool(config,"includeArtifacts",true);err!=nil{return nil,err}
        t,err:=l.submitMessage(p,gid,credential,args["message"],config["taskPushNotificationConfig"]);if err!=nil{return nil,err}
        if method=="SendMessage"&&!immediate{ticker:=time.NewTicker(100*time.Millisecond);defer ticker.Stop();for !terminalTask(t.State)&&t.State!="auth"&&t.State!="input"{select{case <-ctx.Done():return nil,ctx.Err();case <-ticker.C:};t,err=l.DelegatedGet(p,gid,credential,t.ID);if err!=nil{return nil,err}}}
        config["id"],_=json.Marshal(t.ID);view,err:=l.A2A(ctx,p,gid,credential,"GetTask",config);if err!=nil{return nil,err};if method=="SendMessage"&&!immediate&&t.ReplyMode=="message"{return map[string]any{"message":view.(map[string]any)["status"].(map[string]any)["message"]},nil};return map[string]any{"task":view},nil
    }
    if strings.Contains(method,"PushNotificationConfig"){return l.pushCall(p,gid,credential,method,args)}
    if method=="CancelTask"{
        var result any
        err:=l.change(func(d *document)error{if _,err:=l.authorize(d,p,gid,credential);err!=nil{return err};for i:=range d.Tasks{t:=&d.Tasks[i];if t.GrantID!=gid||t.ID!=a2aString(args,"id"){continue};if terminalTask(t.State){return ErrA2ACancel};effect:="none";if t.State=="working"{effect="unknown"};t.Failure=reason("UNKNOWN",t.AttemptID,effect);if err:=l.event(d,t,"canceled","CANCELED");err!=nil{return err};var err error;result,err=l.wireTask(*d,*t,args);return err};return ErrA2ANotFound});return result,err
    }
    var result any
    err:=l.state.Update(func(tx *store.Tx)error{
        d,err:=l.load(tx);if err!=nil{return err};g,err:=l.authorize(&d,p,gid,credential);if err!=nil{return err}
        if method=="agent.card"||method=="GetExtendedAgentCard"{modes:=[]string{"text/plain","application/json"};for _,kind:=range []string{"image/png","application/pdf"}{if l.media[g.Profile][kind]{modes=append(modes,kind)}};result=map[string]any{"name":"Agenux-cli","description":"Delegated "+g.Profile+" tasks","version":l.BuildVersion,"supportedInterfaces":[]any{map[string]string{"url":"a2x://"+l.instance,"protocolBinding":"A2X","protocolVersion":"1.0"}},"capabilities":map[string]bool{"streaming":true,"pushNotifications":len(l.endpoints)>0,"extendedAgentCard":true},"defaultInputModes":modes,"defaultOutputModes":[]string{"text/plain"},"skills":[]any{map[string]any{"id":g.Profile,"name":g.Profile,"description":"Execute the authorized server profile","tags":[]string{"delegated"}}}};return nil}
        if strings.Contains(method,"PushNotificationConfig"){return ErrA2APush}
        if method=="ListTasks"{
            rows:=[]Task{};var after int64
            if value:=a2aString(args,"statusTimestampAfter");value!=""{parsed,err:=time.Parse(time.RFC3339Nano,value);if err!=nil{return ErrA2AInput};after=parsed.UnixMilli()}
            for _,t:=range d.Tasks{if t.GrantID==gid&&(a2aString(args,"contextId")==""||taskContext(t)==a2aString(args,"contextId"))&&(a2aString(args,"status")==""||"TASK_STATE_"+wireStates[t.State]==a2aString(args,"status"))&&statusEvents(t)[len(statusEvents(t))-1].At>=after{rows=append(rows,t)}}
            sort.Slice(rows,func(i,j int)bool{return statusEvents(rows[i])[len(statusEvents(rows[i]))-1].Seq>statusEvents(rows[j])[len(statusEvents(rows[j]))-1].Seq})
            size,err:=a2aInteger(args,"pageSize",50,1,100);if err!=nil{return err}
            scope:=digest(gid+"\x00"+a2aString(args,"contextId")+"\x00"+a2aString(args,"status")+"\x00"+a2aString(args,"statusTimestampAfter"))[:16]
            last:=uint64(9007199254740991);if token:=a2aString(args,"pageToken");token!=""{raw,err:=base64.RawURLEncoding.DecodeString(token);var parsed struct{Scope string `json:"scope"`;Last uint64 `json:"last"`};if err!=nil||len(raw)>256||json.Unmarshal(raw,&parsed)!=nil||parsed.Scope!=scope||parsed.Last>9007199254740991{return ErrA2AInput};last=parsed.Last}
            total:=len(rows);selected:=[]Task{};for _,t:=range rows{if statusEvents(t)[len(statusEvents(t))-1].Seq<last{selected=append(selected,t)}}
            more:=len(selected)>size;if more{selected=selected[:size]};token:="";if more{raw,_:=json.Marshal(map[string]any{"scope":scope,"last":statusEvents(selected[len(selected)-1])[len(statusEvents(selected[len(selected)-1]))-1].Seq});token=base64.RawURLEncoding.EncodeToString(raw)}
            views:=[]any{};options:=map[string]json.RawMessage{};for key,value:=range args{options[key]=value};if len(options["includeArtifacts"])==0{options["includeArtifacts"]=json.RawMessage("false")}
            for _,t:=range selected{view,err:=l.wireTask(d,t,options);if err!=nil{return err};views=append(views,view)};result=map[string]any{"tasks":views,"pageSize":size,"totalSize":total,"nextPageToken":token};return nil
        }
        for _,t:=range d.Tasks{if t.GrantID!=gid||t.ID!=a2aString(args,"id"){continue}
            switch method{
            case "GetTask":result,err=l.wireTask(d,t,args);return err
            case "SubscribeToTask":if terminalTask(t.State){return ErrA2ATerminal};view,err:=l.wireTask(d,t,args);if err!=nil{return err};result=map[string]any{"task":view,"cursor":statusEvents(t)[len(statusEvents(t))-1].Seq*2+1};return nil
            case "a2x.events":
                var after uint64;if raw:=args["after"];len(raw)>0{if string(raw)=="null"||json.Unmarshal(raw,&after)!=nil||after>9007199254740991{return ErrA2AInput}}
                events:=[]any{};rows:=0;for _,e:=range statusEvents(t){if e.Seq*2+1<=after{continue};if rows>=100{break};rows++
                    if e.State=="completed"&&t.State=="completed"&&e.Seq*2>after{events=append(events,map[string]any{"seq":e.Seq*2,"event":map[string]any{"artifactUpdate":map[string]any{"taskId":t.ID,"contextId":taskContext(t),"artifact":a2aArtifact(t),"lastChunk":true}}})}
                    events=append(events,map[string]any{"seq":e.Seq*2+1,"event":map[string]any{"statusUpdate":map[string]any{"taskId":t.ID,"contextId":taskContext(t),"status":map[string]string{"state":"TASK_STATE_"+wireStates[e.State],"timestamp":wireTime(e.At)}}}})
                };result=map[string]any{"events":events,"terminal":rows<100&&(terminalTask(t.State)||t.State=="auth"||t.State=="input")};return nil
            };return ErrA2AMethod
        };return ErrA2ANotFound
    });return result,err
}
