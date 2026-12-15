package execution

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/task"
    "slices"
    "strings"
    "testing"
)

func TestDelegatedBrokerProfile(t *testing.T){
    const owner="a82063cc-0cca-476d-a4c2-977ab4735845"
    const grant="241e114d-97d5-4110-83b7-dfe2b8dc8a36"
    principal:=IsolatedProfile{Principal:owner,Username:"owner",UID:501,GID:502,Home:"/home/owner",SSHLogin:true,groups:[]uint32{503},
        Native:adapter.Profile{Type:"codex",DataRoot:"/data",Executable:"/bin/codex",Environment:[]string{"HOME=/home/owner","CODEX_HOME=/home/owner/.codex","XDG_DATA_HOME=/home/owner/.local","OPENAI_API_KEY=unused"}},
        TaskExecutor:&TaskIdentity{Username:"worker",UID:701,GID:702,Home:"/home/worker"},
        Tasks:[]FixedTaskProfile{{Name:"super",Protocol:"native"}}}
    policy:=&IsolatedPolicy{manageRuntime:true,controlUID:801,profiles:map[string]IsolatedProfile{owner:principal}}
    route:=NativeRoute{Owner:owner,Grant:grant,Profile:"super"}
    req:=BrokerRequest{Principal:grant,Operation:"launch",Delegation:&route}
    scoped,err:=policy.routed(req);if err!=nil{t.Fatal(err)}
    worker:=scoped.profiles[grant]
    if !scoped.manageRuntime||scoped.delegatedKey==""||scoped.revisions(worker.Native).Root!=policy.revisions(principal.Native).Root{t.Fatal("runtime binding")}
    if len(scoped.profiles)!=1||worker.UID!=701||worker.GID!=702||worker.SSHLogin||worker.Home!="/home/worker"||worker.Username!="worker"||
        len(worker.groups)!=0||worker.TaskExecutor!=nil||len(worker.Tasks)>0||worker.Native.Executable!=principal.Native.Executable{t.Fatal("worker identity")}
    if !slices.Equal(worker.Native.Environment,[]string{"HOME=/home/worker",adapter.Lookup("codex").ConfigPath(worker.Native,grant)}){t.Fatal("owner settings leaked",worker.Native.Environment)}
    for _,bad:=range []BrokerRequest{
        {Principal:owner,Delegation:&route},{Principal:grant,Operation:"external",Delegation:&route},
        {Principal:grant,Delegation:&NativeRoute{Owner:owner,Grant:grant,Profile:"other"}},
        {Principal:grant,Delegation:&NativeRoute{Owner:grant,Grant:grant,Profile:"super"}},
    }{if _,err=policy.routed(bad);err==nil{t.Fatal("invalid delegation")}}
    contracts:=[]task.Profile{{Name:"super",Native:true}}
    if _,err=deploymentTasks(policy.profiles,contracts);err!=nil{t.Fatal(err)}
    if _,err=deploymentTasks(policy.profiles,[]task.Profile{{Name:"super"}});err==nil{t.Fatal("fixed contract elevated")}
    if validFixedProfile(FixedTaskProfile{Name:"super",Protocol:"native",Executable:"/bin/other"}){t.Fatal("custom native program")}
    for _,id:=range []*TaskIdentity{nil,{Username:"worker",UID:501,GID:702,Home:"/home/worker"},{Username:"worker",UID:701,GID:0,Home:"/home/worker"}}{
        bad:=principal;bad.TaskExecutor=id
        if _,err=bad.DelegatedProfile(route);err==nil{t.Fatal("bad task identity")}
    }
    missing:=principal;missing.TaskExecutor=nil
    if _,err=deploymentTasks(map[string]IsolatedProfile{owner:missing},contracts);err==nil{t.Fatal("missing task account")}
    principal.Tasks=[]FixedTaskProfile{{Name:"super",Protocol:"text",Executable:"/bin/fixed",Directory:"/work",TimeoutSeconds:20}}
    if _,err=deploymentTasks(map[string]IsolatedProfile{owner:principal},contracts);err==nil{t.Fatal("native grant to fixed program")}
}

func TestApplicationCLINeedsManagedInstance(t *testing.T){
    for _,agent:=range adapter.SystemTypes(){
        for _,rt:=range []TextRuntime{{Agent:agent},{Agent:agent,Bundle:"/alternate"},{Agent:agent,ManagedRoot:"/other"}}{
            if _,_,err:=rt.resolve();err==nil{t.Fatal("unbound CLI accepted",agent)}
        }
    }
}

func TestNativeResourceScope(t *testing.T){
    const owner="a82063cc-0cca-476d-a4c2-977ab4735845"
    const grant="241e114d-97d5-4110-83b7-dfe2b8dc8a36"
    const other="ba9ae010-6fa0-4cf8-a0cf-aef8f489aca3"
    p:=IsolatedProfile{Principal:owner,UID:501,GID:502,Native:adapter.Profile{Type:"opencode",Executable:"/opt/opencode",DataRoot:"/data"},
        Tasks:[]FixedTaskProfile{{Name:"super",Protocol:"native"}},TaskExecutor:&TaskIdentity{Username:"worker",UID:701,GID:702,Home:"/home/worker"}}
    for _,id:=range []string{grant,other}{
        p.TaskExecutor.History=append(p.TaskExecutor.History,adapter.HistorySource{Principal:id,ID:"source",Instance:owner,Type:"opencode",Root:"/snapshots",File:id,SHA256:strings.Repeat("a",64)})
        p.TaskExecutor.External=append(p.TaskExecutor.External,adapter.ExternalTarget{Principal:id,ID:"remote",Type:"opencode",Endpoint:"http://127.0.0.1:4096",NativeID:"ses_12345678901234567890123456",Directory:"/work",Version:"1.0.0",Executable:"/opt/opencode",CredentialFile:"/key/"+id})
    }
    if !p.validDelegatedResources(map[string]bool{owner:true}){t.Fatal("invalid grant resources")}
    if p.validDelegatedResources(map[string]bool{other:true}){t.Fatal("owner resource")}
    policy:=IsolatedPolicy{profiles:map[string]IsolatedProfile{owner:p}}
    for _,op:=range []string{"history-import","external","external-probe"}{
        scoped,err:=policy.routed(BrokerRequest{Operation:op,Principal:grant,Delegation:&NativeRoute{Owner:owner,Grant:grant,Profile:"super"}})
        if err!=nil{t.Fatal(err)}
        worker:=scoped.profiles[grant]
        if len(worker.History)!=1||worker.History[0].Principal!=grant||len(worker.External)!=1||worker.External[0].Principal!=grant{t.Fatal("cross-grant resource")}
    }
}
