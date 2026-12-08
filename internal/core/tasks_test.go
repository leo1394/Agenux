package core

import (
    "context"
    "encoding/json"
    "testing"
    "time"
)
func TestTasksRPCRequiresMFAAndGrantScope(t *testing.T){
    s,owner:=fixture(t);if err:=s.wireTasks([]string{"report"});err!=nil{t.Fatal(err)}
    other:=owner;other.ID="00000000-0000-4000-8000-000000000099"
    foreign,err:=s.tasks.Create(other,"worker","report",3600,1);if err!=nil{t.Fatal(err)}
    peer,_:=connect(t,s,context.Background());c:=rpc(peer);initialized(t,c)
    if got:=errorMessage(t,c.call(t,"grant.create",map[string]any{"actorId":"worker","profile":"report"}));got!="MFA verification required"{t.Fatal(got)}
    if result:=c.call(t,"auth.verify",map[string]string{"code":codeAt(time.Now())});string(result["result"])!="{}"{t.Fatal("authentication failed")}
    created:=c.call(t,"grant.create",map[string]any{"actorId":"worker","profile":"report","principalId":other.ID})
    var grant struct{GrantID,Credential,PrincipalID string};if json.Unmarshal(created["result"],&grant)!=nil||grant.PrincipalID!=owner.ID||grant.Credential==""{t.Fatal("identity binding failed")}
    args:=map[string]any{"grantId":grant.GrantID,"credential":grant.Credential,"method":"tasks.submit","params":map[string]any{"profile":"report","idempotencyKey":"one","text":"fixed input"}}
    submitted:=c.call(t,"delegated.call",args);var task struct{TaskID,State,PrincipalID string};if json.Unmarshal(submitted["result"],&task)!=nil||task.TaskID==""||task.State!="queued"||task.PrincipalID!=owner.ID{t.Fatal("submit failed")}
    repeated:=c.call(t,"delegated.call",args);var duplicate struct{TaskID string};json.Unmarshal(repeated["result"],&duplicate);if duplicate.TaskID!=task.TaskID{t.Fatal("duplicate submission")}
    args["grantId"]=foreign.GrantID;args["credential"]=foreign.Credential
    if got:=errorMessage(t,c.call(t,"delegated.call",args));got!="Delegation denied"{t.Fatal(got)}
    c.call(t,"grant.revoke",map[string]string{"grantId":grant.GrantID})
    args["grantId"]=grant.GrantID;args["credential"]=grant.Credential
    if got:=errorMessage(t,c.call(t,"delegated.call",args));got!="Delegation denied"{t.Fatal(got)}
    got,err:=s.tasks.Get(owner,task.TaskID);if err!=nil||got.State!="canceled"{t.Fatal(got.State,err)}
}
func TestBlockingA2ASendReleasesConnectionOnEOF(t *testing.T){
    s,owner:=fixture(t);if err:=s.wireTasks([]string{"report"});err!=nil{t.Fatal(err)}
    grant,err:=s.tasks.Create(owner,"worker","report",3600,1);if err!=nil{t.Fatal(err)}
    ctx,cancel:=context.WithCancel(context.Background());defer cancel();peer,done:=connect(t,s,ctx);c:=rpc(peer);authenticated(t,c,time.Now())
    frame,_:=json.Marshal(map[string]any{"jsonrpc":"2.0","id":50,"method":"delegated.call","params":map[string]any{"grantId":grant.GrantID,"credential":grant.Credential,"method":"SendMessage","params":map[string]any{"message":map[string]any{"messageId":"waiting","role":"ROLE_USER","parts":[]any{map[string]string{"text":"synthetic"}}}}}})
    if _,err=peer.Write(append(frame,'\n'));err!=nil{t.Fatal(err)}
    ready:=false;deadline:=time.Now().Add(2*time.Second);for time.Now().Before(deadline){rows,err:=s.tasks.List(owner);if err!=nil{t.Fatal(err)};if len(rows)==1{ready=true;break};time.Sleep(10*time.Millisecond)};if !ready{t.Fatal("request did not reach wait")}
    peer.Close();select{case <-done:case <-time.After(time.Second):cancel();<-done;t.Fatal("blocking A2A hid peer EOF")}
}
