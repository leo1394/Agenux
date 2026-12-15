package adapter

import (
    "context"
    "encoding/json"
    "path/filepath"
    "reflect"
    "strings"
    "testing"
)

func TestRegistryContract(t *testing.T){
    if Lookup("untrusted").System(){t.Fatal("unknown type registered")}
    d:=Lookup("codex");d.Type="fixture"
    if !registry(d)["fixture"].System()||Lookup("fixture").System(){t.Fatal("registry leaked")}
    incompatible:=d;incompatible.ClientTools=true
    for _,entries:=range [][]Definition{{d,d},{{Type:"incomplete"}},{incompatible}}{
        func(){defer func(){if recover()==nil{t.Fatal("invalid registration")}}();registry(entries...)}()
    }
}

func TestExactThreadBindings(t *testing.T){
    state,repo,owner,a:=fixture(t)
    b,err:=repo.Open(owner);if err!=nil{t.Fatal(err)}
    p:=profile();p.Type="codex";p.Executable="/opt/codex"
    p.Environment=append(p.Environment,"CODEX_HOME="+filepath.Join(p.DataRoot,owner.ID,".codex"))
    ids:=map[string]string{a:"10000000-0000-7000-8000-000000000001",b:"10000000-0000-7000-8000-000000000002"}
    calls:=0
    create:=func(ctx context.Context,plan Plan)(string,error){calls++;return ids[plan.Session],nil}
    for _,sid:=range []string{a,b,a,b}{
        n,err:=New(state,repo,p,create);if err!=nil{t.Fatal(err)}
        plan,err:=n.Plan(context.Background(),owner,sid)
        if err!=nil||plan.NativeID!=ids[sid]||!reflect.DeepEqual(plan.Args,[]string{"--no-daemon","--sandbox","workspace-write","--ask-for-approval","on-request","resume",ids[sid]}){t.Fatal(plan.Args,err)}
    }
    if calls!=2{t.Fatal("recreated a bound conversation")}
    if _,err:=OfflineBinding(p,owner.ID,a,"",ids[a]);err==nil{t.Fatal("imported an unverified thread")}
    if _,err:=New(state,repo,p,nil);err==nil{t.Fatal("missing creator")}
    for _,bad:=range []string{"","--last","ses_abc",ids[b]+" extra"}{if Lookup(p.Type).ValidID(bad){t.Fatal("invalid thread accepted")}}
}

func TestThreadProtocolRejectsWrongResponse(t *testing.T){
    id:="10000000-0000-7000-8000-000000000001"
    for _,reply:=range []string{`{"id":2,"error":{"message":"sensitive"}}`,`{"id":2,"result":{"thread":{"id":"--last","cwd":"/work"}}}`,`{"id":9,"result":{}}`}{
        var in strings.Builder
        _,err:=CodexThread(&in,strings.NewReader("{\"id\":1,\"result\":{}}\n"+reply+"\n"),"/work","test",id)
        if err==nil||strings.Contains(err.Error(),"sensitive"){t.Fatal("unsafe protocol response")}
        var request map[string]any
        if json.Unmarshal([]byte(strings.Split(in.String(),"\n")[2]),&request)!=nil||request["method"]!="thread/read"{t.Fatal("not an exact read")}
    }
}
