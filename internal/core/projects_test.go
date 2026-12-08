package core

import (
    "agenux-cli/internal/identity"
    "context"
    "encoding/json"
    "errors"
    "os"
    "path/filepath"
    "testing"
    "time"
)
func TestProjectRPCProvisionFailureArchiveAndTombstone(t *testing.T){
    s,p:=terminalFixture(t);root:=t.TempDir();calls:=0;var ids []string
    s.projectDirectory=func(p identity.Principal,id string)(string,error){return filepath.Join(root,p.ID,id),nil}
    s.provisionProject=func(ctx context.Context,p identity.Principal,id string)error{calls++;ids=append(ids,id);if calls==1{return errors.New("synthetic unavailable")};path,_:=s.projectDirectory(p,id);return os.MkdirAll(path,0700)}
    peer,_:=connect(t,s,context.Background());c:=rpc(peer);authenticated(t,c,time.Now())
    response:=c.call(t,"project.create",map[string]any{"name":"test"});if len(response["error"])==0{t.Fatal("failure hidden")}
    if result:=string(c.call(t,"project.list",map[string]any{})["result"]);result!="[]"{t.Fatal(result)}
    response=c.call(t,"project.create",map[string]any{"name":"test"});if len(response["error"])>0||ids[0]!=ids[1]{t.Fatal(string(response["error"]),ids)}
    var project struct{Name,Path string};json.Unmarshal(response["result"],&project);if st,e:=os.Stat(project.Path);e!=nil||!st.IsDir(){t.Fatal(e)}
    var opened struct{SessionID string};json.Unmarshal(c.call(t,"session.open",map[string]any{"project":"test"})["result"],&opened)
    response=c.call(t,"terminal.open",map[string]any{"sessionId":opened.SessionID,"mode":"view","cols":80,"rows":24});if len(response["error"])>0{t.Fatal(string(response["error"]))}
    if got:=errorMessage(t,c.call(t,"project.archive",map[string]any{"name":"test"}));got!="Project busy"{t.Fatal(got)}
    c.call(t,"session.stop",map[string]any{"sessionId":opened.SessionID})
    response=c.call(t,"project.archive",map[string]any{"name":"test"});if len(response["error"])>0{t.Fatal(string(response["error"]))}
    if got:=errorMessage(t,c.call(t,"session.resume",map[string]any{"sessionId":opened.SessionID}));got!="Workspace archived"{t.Fatal(got)}
    if got:=errorMessage(t,c.call(t,"project.delete",map[string]any{"name":"test"}));got!="Project has sessions; delete them first"{t.Fatal(got)}
    c.call(t,"session.delete",map[string]any{"sessionId":opened.SessionID});response=c.call(t,"project.delete",map[string]any{"name":"test"});if len(response["error"])>0{t.Fatal(string(response["error"]))}
    response=c.call(t,"project.create",map[string]any{"name":"test"});if len(response["error"])>0{t.Fatal(string(response["error"]))}
    if ids[2]==ids[1]{t.Fatal("old project directory reused")};if rows,e:=s.sessions.Projects(p);e!=nil||len(rows)!=1{t.Fatal(e)}
}
