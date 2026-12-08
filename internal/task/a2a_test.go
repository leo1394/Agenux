package task

import (
    "context"
    "encoding/json"
    "testing"
)
func params(value any)map[string]json.RawMessage{data,_:=json.Marshal(value);var result map[string]json.RawMessage;json.Unmarshal(data,&result);return result}
func TestA2AMessageLifecycleScopeAndEvents(t *testing.T){
    l,_:=testLedger(t);g:=issue(t,l);other:=issue(t,l);ctx:=context.Background()
    request:=params(map[string]any{"message":map[string]any{"messageId":"one","role":"ROLE_USER","parts":[]any{map[string]string{"text":"synthetic"}}},"configuration":map[string]any{"returnImmediately":true}})
    result,err:=l.A2A(ctx,owner,g.GrantID,g.Credential,"SendMessage",request);if err!=nil{t.Fatal(err)};id:=result.(map[string]any)["task"].(map[string]any)["id"].(string)
    again,err:=l.A2A(ctx,owner,g.GrantID,g.Credential,"SendMessage",request);if err!=nil||again.(map[string]any)["task"].(map[string]any)["id"]!=id{t.Fatal("message duplicated",err)}
    if _,err=l.A2A(ctx,owner,other.GrantID,other.Credential,"GetTask",params(map[string]any{"id":id}));err!=ErrA2ANotFound{t.Fatal("cross-grant read",err)}
    active,err:=l.Claim();if err!=nil{t.Fatal(err)};if err=l.Finish(id,active.AttemptID,"fixed result","","none");err!=nil{t.Fatal(err)}
    view,err:=l.A2A(ctx,owner,g.GrantID,g.Credential,"GetTask",params(map[string]any{"id":id}));if err!=nil{t.Fatal(err)}
    task:=view.(map[string]any);if task["status"].(map[string]any)["state"]!="TASK_STATE_COMPLETED"||len(task["artifacts"].([]any))!=1{t.Fatal("artifact/state missing")}
    events,err:=l.A2A(ctx,owner,g.GrantID,g.Credential,"a2x.events",params(map[string]any{"id":id}));if err!=nil{t.Fatal(err)}
    rows:=events.(map[string]any)["events"].([]any);if len(rows)!=4||events.(map[string]any)["terminal"]!=true{t.Fatal("event sequence missing")}
    cursor:=rows[len(rows)-1].(map[string]any)["seq"]
    empty,err:=l.A2A(ctx,owner,g.GrantID,g.Credential,"a2x.events",params(map[string]any{"id":id,"after":cursor}));if err!=nil||len(empty.(map[string]any)["events"].([]any))!=0{t.Fatal("cursor repeated events",err)}
    if _,err=l.A2A(ctx,owner,g.GrantID,g.Credential,"CancelTask",params(map[string]any{"id":id}));err!=ErrA2ACancel{t.Fatal(err)}
}
func TestA2AConfigFailureDoesNotCreateTask(t *testing.T){
    l,_:=testLedger(t);g:=issue(t,l)
    _,err:=l.A2A(context.Background(),owner,g.GrantID,g.Credential,"SendMessage",params(map[string]any{"message":map[string]any{"messageId":"one","role":"ROLE_USER","parts":[]any{map[string]string{"text":"synthetic"}}},"configuration":map[string]any{"includeArtifacts":"bad"}}))
    if err!=ErrA2AInput{t.Fatal(err)};rows,err:=l.List(owner);if err!=nil||len(rows)!=0{t.Fatal("failed request created task",err)}
}
func TestStructuredReplyAndStaleAttemptFence(t *testing.T){
    l,_:=testLedger(t);g:=issue(t,l);ctx:=context.Background()
    message:=map[string]any{"messageId":"structured","role":"ROLE_USER","parts":[]any{map[string]string{"text":"synthetic"}}}
    tsk,err:=l.SubmitMessage(owner,g.GrantID,g.Credential,params(map[string]any{"message":message})["message"]);if err!=nil{t.Fatal(err)}
    active,err:=l.Claim();if err!=nil{t.Fatal(err)};parts:=json.RawMessage(`[{"data":{"answer":42}},{"text":"fixed"}]`)
    if err=l.finish(tsk.ID,"wrong", "fixed",parts,"message","","none");err!=ErrUnavailable{t.Fatal("stale result accepted",err)}
    if err=l.finish(tsk.ID,active.AttemptID,"fixed",json.RawMessage(`[{"text":"x","url":"https://example.invalid"}]`),"message","","none");err!=ErrRequest{t.Fatal("ambiguous part accepted",err)}
    if err=l.finish(tsk.ID,active.AttemptID,"fixed",parts,"message","","none");err!=nil{t.Fatal(err)}
    reply,err:=l.A2A(ctx,owner,g.GrantID,g.Credential,"SendMessage",params(map[string]any{"message":message}));if err!=nil{t.Fatal(err)}
    body:=reply.(map[string]any);if _,ok:=body["task"];ok{t.Fatal("message mode returned task")};m,ok:=body["message"].(map[string]any);if !ok||string(m["parts"].(json.RawMessage))!=string(parts){t.Fatal("structured result lost")}
    loaded,err:=l.Get(owner,tsk.ID);if err!=nil||loaded.ReplyMode!="message"||string(loaded.ResultParts)!=string(parts){t.Fatal("result did not persist",err)}
}
func TestA2APaginationScopeAndInvalidFilter(t *testing.T){
    l,_:=testLedger(t);g:=issue(t,l);other:=issue(t,l);ctx:=context.Background()
    submit(t,l,g,"first");submit(t,l,g,"second");submit(t,l,g,"third")
    page,err:=l.A2A(ctx,owner,g.GrantID,g.Credential,"ListTasks",params(map[string]any{"pageSize":1}));if err!=nil{t.Fatal(err)}
    first:=page.(map[string]any);token:=first["nextPageToken"].(string);if token==""{t.Fatal("missing cursor")}
    next,err:=l.A2A(ctx,owner,g.GrantID,g.Credential,"ListTasks",params(map[string]any{"pageSize":1,"pageToken":token}));if err!=nil{t.Fatal(err)}
    one:=first["tasks"].([]any)[0].(map[string]any)["id"];two:=next.(map[string]any)["tasks"].([]any)[0].(map[string]any)["id"];if one==two{t.Fatal("cursor repeated row")}
    if _,err=l.A2A(ctx,owner,other.GrantID,other.Credential,"ListTasks",params(map[string]any{"pageToken":token}));err!=ErrA2AInput{t.Fatal("cross-grant cursor accepted",err)}
    if _,err=l.A2A(ctx,owner,g.GrantID,g.Credential,"ListTasks",params(map[string]any{"contextId":123}));err!=ErrA2AInput{t.Fatal("invalid filter broadened query",err)}
}
