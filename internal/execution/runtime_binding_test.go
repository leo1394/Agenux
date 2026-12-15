package execution

import (
    agentruntime "agenux-cli/internal/runtime"
    "agenux-cli/internal/adapter"
    "testing"
)

const testBindingID="1440ccba-26d1-4be1-891f-ef9849f54519"

func codexBinding(t *testing.T)(adapter.Profile,agentruntime.RuntimeBinding){
    t.Helper()
    n:=adapter.Profile{Type:"codex",DataRoot:t.TempDir(),Executable:"/opt/agents/codex",Environment:[]string{"SECRET=do-not-publish"}}
    b,err:=agentruntime.BindingFor("codex-main",testBindingID,997,[]adapter.Profile{n})
    if err!=nil{t.Fatal(err)}
    return n,b
}

func TestNamedRuntimeUsesNativeProgram(t *testing.T){
    _,b:=codexBinding(t)
    rt,err:=(TextRuntime{Instance:"codex-main",CodexAuthFile:"/consumer/auth.json"}).bind(b)
    if err!=nil||rt.Agent!="codex"||rt.Model!=adapter.AstraBaseline||rt.CodexAuthFile!="/consumer/auth.json"||rt.Bundle!=""{t.Fatal("consumer resolution",err)}
}

func TestNamedRuntimeRejectsOverridesAndReplacement(t *testing.T){
    n,b:=codexBinding(t)
    original:=TextRuntime{Instance:b.Name}
    for _,change:=range []func(*TextRuntime){
        func(r *TextRuntime){r.Bundle="/other"},
        func(r *TextRuntime){r.ManagedRoot="/other"},
        func(r *TextRuntime){r.BunExecutable="/other"},
        func(r *TextRuntime){r.Instance="another"},
        func(r *TextRuntime){r.Agent="pi"},
    }{
        rt:=original;change(&rt)
        if _,err:=rt.bind(b);err==nil{t.Fatal("conflicting runtime")}
    }
    rt,err:=original.bind(b);if err!=nil{t.Fatal(err)}
    b.ID="78ec030c-b236-4e60-9faa-19a2039e5288"
    if _,err=rt.bind(b);err==nil{t.Fatal("reused instance name")}
    for _,name:=range []string{"","../codex-main","go-accept-private","discover","a/b"}{
        if _,err=agentruntime.BindingFor(name,testBindingID,997,[]adapter.Profile{n});err==nil{t.Fatal("invalid name",name)}
    }
    other:=n;other.Executable="/different/codex"
    if _,err=agentruntime.BindingFor("codex-main",testBindingID,997,[]adapter.Profile{n,other});err==nil{t.Fatal("ambiguous native runtime")}
    if _,_,err=(TextRuntime{Agent:"codex",Bundle:n.Executable}).resolve();err==nil{t.Fatal("standalone Codex accepted")}
}


func TestEverySystemCLIHasAnIsolatedApplicationBinding(t *testing.T){
    for _,kind:=range adapter.SystemTypes(){
        p:=adapter.Profile{Type:kind,DataRoot:"/data",Executable:"/bin/"+kind,Environment:[]string{"SECRET=private"}}
        b,err:=agentruntime.BindingFor("managed",testBindingID,997,[]adapter.Profile{p})
        if err!=nil{t.Fatal(kind,err)}
        rt,err:=(TextRuntime{Instance:b.Name,Model:"configured"}).bind(b)
        if err!=nil||rt.Agent!=kind||rt.instanceID!=b.ID||len(b.Revisions().Native.Environment)!=0{t.Fatal("binding",kind,err)}
        if adapter.Lookup(kind).Application().Mode==adapter.HeadlessCLI{
            rt.entry=p.Executable
            if rt.validate()==nil{t.Fatal("no provider gateway",kind)}
            rt.CodexAuthFile="/private/auth.json"
            rt.ProviderProxySocket="/run/egress.sock"
            rt.CAFile="/etc/ca.pem"
            if rt.validate()==nil{t.Fatal("foreign credential",kind)}
        }
    }
}
