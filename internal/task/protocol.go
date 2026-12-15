package task

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/store"
    "encoding/json"
    "context"
)

func (l *Ledger) view(d document,t Task)map[string]any{
    actor:="";for _,g:=range d.Grants{if g.ID==t.GrantID{actor=g.Actor;break}}
    var failure any;var attempt any;var artifact any
    if t.Failure!=nil{f:=t.Failure;failure=map[string]any{"code":f.Code,"attemptId":f.AttemptID,"sideEffect":f.SideEffect,"operatorAction":f.OperatorAction,"retryable":f.Retryable,"retryAfter":f.RetryAfter}}
    if t.AttemptID!=""{attempt=t.AttemptID};if t.State=="completed"{artifact=map[string]any{"name":"report.txt","mimeType":"text/plain","text":t.Artifact,"sha256":digest(t.Artifact)}}
    if t.State=="completed"&&len(t.ResultParts)>0&&string(t.ResultParts)!="null"{a:=artifact.(map[string]any);a["parts"]=t.ResultParts;a["sha256"]=digest(string(t.ResultParts));if t.ReplyMode!=""{a["replyMode"]=t.ReplyMode}}
    result:=map[string]any{"taskId":t.ID,"grantId":t.GrantID,"actorId":actor,"principalId":t.Principal,"instanceId":l.instance,"profile":t.Profile,"state":t.State,"attemptId":attempt,"createdAt":t.Created,"failure":failure,"artifact":artifact,"usage":t.Usage,"model":nil,"error":nil}
    if t.NativeSession!=""{result["sessionId"]=t.NativeSession;result["contextId"]=t.ContextID;if t.NativeRun!=""{result["runId"]=t.NativeRun;result["resultSource"]="controller"}}
    attempts,timing:=attemptHistory(t,l.now().UnixMilli());result["attempts"]=attempts;result["timing"]=timing
    if t.Model!=""{result["model"]=t.Model};if t.Dispatch!=nil{result["dispatchContext"]=t.Dispatch};return result
}
func (l *Ledger) View(p identity.Principal,id string)(map[string]any,error){
    if !validOwner(p){return nil,ErrUnavailable};var result map[string]any
    err:=l.state.Update(func(tx *store.Tx)error{d,err:=l.load(tx);if err!=nil{return err};for _,t:=range d.Tasks{if t.Principal==p.ID&&t.ID==id{result=l.view(d,t);return nil}};return ErrUnavailable});return result,err
}
func (l *Ledger) List(p identity.Principal)([]map[string]any,error){
    if !validOwner(p){return nil,ErrUnavailable};result:=[]map[string]any{}
    err:=l.state.Update(func(tx *store.Tx)error{d,err:=l.load(tx);if err!=nil{return err};for i:=len(d.Tasks)-1;i>=0&&len(result)<100;i--{if t:=d.Tasks[i];t.Principal==p.ID{result=append(result,l.view(d,t))}};return nil});return result,err
}
// Delegated is called only after the transport's normal principal/MFA checks.
// A2A is wired only in the candidate core; production capabilities remain disabled.
func (l *Ledger) Delegated(p identity.Principal,gid,credential,method string,params map[string]json.RawMessage)(any,error){return l.DelegatedContext(context.Background(),p,gid,credential,method,params)}
func (l *Ledger) DelegatedContext(ctx context.Context,p identity.Principal,gid,credential,method string,params map[string]json.RawMessage)(any,error){
    switch method{case "SendMessage","SendStreamingMessage","GetTask","ListTasks","CancelTask","SubscribeToTask","CreateTaskPushNotificationConfig","GetTaskPushNotificationConfig","ListTaskPushNotificationConfigs","DeleteTaskPushNotificationConfig","GetExtendedAgentCard","agent.card","a2x.events":return l.A2A(ctx,p,gid,credential,method,params)}
    stringValue:=func(key string)string{var value string;json.Unmarshal(params[key],&value);return value}
    if method=="tasks.submit"{
        t,err:=l.SubmitWithDispatch(p,gid,credential,stringValue("profile"),stringValue("idempotencyKey"),stringValue("text"),params["dispatchContext"]);if err!=nil{return nil,err};return l.View(p,t.ID)
    }
    var result any
    err:=l.state.Update(func(tx *store.Tx)error{
        d,err:=l.load(tx);if err!=nil{return err};if _,err=l.authorize(&d,p,gid,credential);err!=nil{return err}
        if method=="tasks.list"{rows:=[]map[string]any{};for i:=len(d.Tasks)-1;i>=0&&len(rows)<100;i--{t:=d.Tasks[i];if t.Principal==p.ID&&t.GrantID==gid{rows=append(rows,l.view(d,t))}};result=map[string]any{"tasks":rows};return nil}
        if method!="tasks.get"&&method!="tasks.events"{return ErrDenied}
        for _,t:=range d.Tasks{if t.Principal!=p.ID||t.GrantID!=gid||t.ID!=stringValue("taskId"){continue}
            if method=="tasks.get"{result=l.view(d,t);return nil}
            var after uint64;if raw:=params["after"];len(raw)>0{if string(raw)=="null"||json.Unmarshal(raw,&after)!=nil||after>9007199254740991{return ErrRequest}}
            events:=[]map[string]any{};cursor:=after
            for _,e:=range t.Events{if e.Seq<=after{continue};var attempt,reason any;if e.AttemptID!=""{attempt=e.AttemptID};if e.Reason!=""{reason=e.Reason}
                row:=map[string]any{"seq":e.Seq,"taskId":t.ID,"attemptId":attempt,"state":e.State,"at":e.At,"reason":reason,"usage":e.Usage,"dispatchId":nil,"nodeRevision":nil,"workPackageId":nil,"workItemId":nil}
                if c:=t.Dispatch;c!=nil{row["dispatchId"]=c.DispatchID;row["nodeRevision"]=c.NodeRevision;row["workPackageId"]=c.WorkPackageID;row["workItemId"]=c.WorkPackageID;if c.WorkItemID!=nil{row["workItemId"]=*c.WorkItemID}}
                events=append(events,row);cursor=e.Seq;if len(events)==100{break}
            };result=map[string]any{"events":events,"nextCursor":cursor};return nil
        };return ErrUnavailable
    });return result,err
}
