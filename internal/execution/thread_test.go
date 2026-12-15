package execution

import (
    "agenux-cli/internal/execution/process"
    "agenux-cli/internal/adapter"
    "context"
    "encoding/json"
    "os"
    "path/filepath"
    "testing"
)

func TestLiveExactThread(t *testing.T){
    bin:=os.Getenv("AGENUX_TEST_CODEX")
    if bin==""||os.Geteuid()==0{t.Skip("set AGENUX_TEST_CODEX to an absolute Codex executable as an unprivileged user")}
    dir:=t.TempDir()
    plan:=adapter.Plan{Executable:bin,Directory:dir,Environment:[]string{"HOME="+dir,"CODEX_HOME="+dir,"PATH=/usr/bin:/bin"}}
    var ids []string
    for _,sid:=range []string{"first","second","unrelated"}{
        plan.Session=sid
        id,err:=process.RunThread(context.Background(),plan,nil);if err!=nil{t.Fatal("create",err)}
        for _,prev:=range ids{if id==prev{t.Fatal("reused thread")}}
        ids=append(ids,id)
    }
    for _,id:=range []string{ids[1],ids[0],ids[1]}{
        plan.NativeID=id
        if got,err:=process.RunThread(context.Background(),plan,nil);err!=nil||got!=id{t.Fatal("read",err)}
    }
    if id,err:=process.ExchangeThread(context.Background(),plan,nil,true);err!=nil||id!=ids[1]{t.Fatal("resume",err)}
    plan.Directory=filepath.Dir(dir)
    if _,err:=process.RunThread(context.Background(),plan,nil);err==nil{t.Fatal("wrong cwd")}
    plan.Directory=dir
    other:=t.TempDir()
    plan.Environment=[]string{"HOME="+other,"CODEX_HOME="+other,"PATH=/usr/bin:/bin"}
    if _,err:=process.RunThread(context.Background(),plan,nil);err==nil{t.Fatal("cross-principal resume")}
}

func TestExactThreadPolicyAndLaunch(t *testing.T){
    d:=isolationFixture();p:=&d.Profiles[0];n:=&p.Native
    n.Type="codex";n.Executable="/opt/codex"
    valid:="CODEX_HOME="+filepath.Join(n.DataRoot,p.Principal,".codex")
    for _,setting:=range []string{"","CODEX_HOME=/shared",valid,"CODEX_HOME=/tmp/../private"}{
        env:=n.Environment
        if setting!=""{n.Environment=append(n.Environment,setting)}
        data,_:=json.Marshal(d);_,err:=parseIsolation(data)
        if (setting==valid)!=(err==nil){t.Fatal(setting,err)}
        n.Environment=env
    }
    n.Environment=append(n.Environment,valid)
    sid:="00000000-0000-4000-8000-000000000002"
    plan:=adapter.Plan{Principal:p.Principal,Session:sid,NativeID:"10000000-0000-7000-8000-000000000003",Executable:n.Executable,Environment:n.Environment,Directory:executionCWD(n.DataRoot,p.Principal,sid,"")}
    plan.Args,_=adapter.Lookup(n.Type).Arguments(*n,p.Principal,sid,plan.NativeID)
    if _,err:=nativePlanArguments(*n,p.Principal,sid,plan);err!=nil{t.Fatal(err)}
    record,err:=threadRecord(sid,*n,plan);if err!=nil{t.Fatal(err)}
    second:=plan;second.NativeID="10000000-0000-7000-8000-000000000004"
    for _,test:=range []struct{instance string;plan adapter.Plan}{{sid,second},{p.Principal,plan}}{
        other,err:=threadRecord(test.instance,*n,test.plan);if err!=nil||record==other{t.Fatal("ambiguous identity")}
    }
    for _,change:=range []func(*adapter.Plan){
        func(a *adapter.Plan){a.Args=[]string{"resume","--last"}},
        func(a *adapter.Plan){a.Args=a.Args[1:]},
        func(a *adapter.Plan){a.NativeID=second.NativeID},
        func(a *adapter.Plan){a.Directory="/tmp"},
        func(a *adapter.Plan){a.Principal=sid},
        func(a *adapter.Plan){a.Environment=[]string{"CODEX_HOME=/tmp"}},
        func(a *adapter.Plan){a.Executable="/bin/sh"},
    }{
        bad:=plan;change(&bad)
        if _,err:=nativePlanArguments(*n,p.Principal,sid,bad);err==nil{t.Fatal("forged launch")}
    }
}

func TestAstraCacheAndScope(t *testing.T){
    file:=filepath.Join(t.TempDir(),"model")
    for _,version:=range []string{"gpt-6.10-astra","gpt-6.9-astra"}{
        if err:=advanceModel(adapter.Lookup("codex").Models(),file,version);err!=nil{t.Fatal(err)}
    }
    if v,err:=currentModel(adapter.Lookup("codex").Models(),file);err!=nil||v!="gpt-6.10-astra"{t.Fatal(v,err)}
    if err:=advanceModel(adapter.Lookup("codex").Models(),file,"--last");err==nil{t.Fatal("invalid model")}
    d:=isolationFixture();d.Profiles[0].ModelPolicy=adapter.FollowAstra
    raw,_:=json.Marshal(d)
    if _,err:=parseIsolation(raw);err==nil{t.Fatal("model policy leaked to another adapter")}
}
func TestLiveAstraSelection(t *testing.T){
    bin:=os.Getenv("AGENUX_TEST_CODEX")
    if bin==""||os.Geteuid()==0{t.Skip("requires unprivileged Codex")}
    dir:=t.TempDir()
    plan:=adapter.Plan{Executable:bin,Directory:dir,Session:"astra",Environment:[]string{"HOME="+dir,"CODEX_HOME="+dir,"PATH=/usr/bin:/bin"}}
    selection:=adapter.CodexSelection{Current:adapter.AstraBaseline}
    id,err:=process.ThreadProcess(context.Background(),plan,nil,false,&selection)
    if err!=nil||!adapter.ValidAstra(selection.Selected){t.Fatal("Astra selection",err)}
    t.Log("Codex selected",selection.Selected)
    plan.NativeID=id
    if got,e:=process.RunThread(context.Background(),plan,nil);e!=nil||got!=id{t.Fatal("read",e)}
}

func TestCodexRevisionSelection(t *testing.T){
    d:=isolationFixture();profile:=d.Profiles[0];n:=&profile.Native
    n.Type="codex";n.Executable="/opt/codex";n.DataRoot=t.TempDir()
    policy:=&IsolatedPolicy{controlUID:d.ControlUID,profiles:map[string]IsolatedProfile{profile.Principal:profile}}
    if _,err:=policy.ManagedRuntime("pi");err==nil{t.Fatal("cross-runtime selection")}
    if r,err:=policy.ManagedRuntime("codex");err!=nil||r.Native.Executable!=n.Executable{t.Fatal(err)}
}
