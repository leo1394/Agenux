package core

import (
    "agenux-cli/internal/adapter"
    "context"
    "encoding/json"
    "strings"
    "testing"
    "time"
)
func TestExternalMethodsRequireMFAAndRegisteredPrincipalScope(t *testing.T){
    s,owner:=fixture(t);s.config.AgentType="opencode";calls:=0
    target:=adapter.ExternalTarget{ID:"registered",Principal:owner.ID,Type:"opencode",Endpoint:"http://127.0.0.1:4096",NativeID:"ses_fixture",Directory:"/fixed/project",Version:"1.19.6",Executable:"/fixed/opencode",CredentialFile:"/root/credentials"}
    var err error;s.external,err=adapter.NewExternal(s.state,s.sessions,[]adapter.ExternalTarget{target},func(context.Context,string,string,string)error{calls++;return nil});if err!=nil{t.Fatal(err)}
    peer,_:=connect(t,s,context.Background());c:=rpc(peer);initialized(t,c)
    if got:=errorMessage(t,c.call(t,"session.external.attach",map[string]string{"targetId":target.ID}));got!="MFA verification required"||calls!=0{t.Fatal(got,calls)}
    if response:=c.call(t,"auth.verify",map[string]string{"code":codeAt(time.Now())});string(response["result"])!="{}"{t.Fatal("auth")}
    if got:=errorMessage(t,c.call(t,"session.external.attach",map[string]string{"targetId":target.ID,"endpoint":"http://127.0.0.1:1"}));got!="ATTACH_CONFIG_INVALID"||calls!=0{t.Fatal(got,calls)}
    if got:=errorMessage(t,c.call(t,"session.external.attach",map[string]string{"targetId":"unknown"}));got!="SESSION_NOT_FOUND"||calls!=0{t.Fatal(got,calls)}
    response:=c.call(t,"session.external.list",map[string]any{});if strings.Contains(string(response["result"]),"credential")||strings.Contains(string(response["result"]),"endpoint")||!strings.Contains(string(response["result"]),"registered"){t.Fatal("target metadata")}
    response=c.call(t,"session.external.attach",map[string]string{"targetId":target.ID});var opened struct{SessionID string};if json.Unmarshal(response["result"],&opened)!=nil||opened.SessionID==""||calls!=1{t.Fatal("attach")}
    target.Version="changed";s.external,err=adapter.NewExternal(s.state,s.sessions,[]adapter.ExternalTarget{target},func(context.Context,string,string,string)error{return nil});if err!=nil{t.Fatal(err)}
    if _,_,err=s.external.Binding(owner,opened.SessionID);err!=adapter.ErrExternalIdentity{t.Fatal("changed binding accepted",err)}
    response=c.call(t,"session.list",map[string]any{});if !strings.Contains(string(response["result"]),"external-service"){t.Fatal("changed target hid session")}
    if response=c.call(t,"session.delete",map[string]string{"sessionId":opened.SessionID});string(response["result"])!="{}"{t.Fatal("delete")}
}
