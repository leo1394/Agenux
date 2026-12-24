package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "context"
    "encoding/json"
    "os"
    "path/filepath"
    "slices"
    "testing"
    "time"
)

func TestCodexCapabilitiesAndDenials(t *testing.T){
    s,owner:=agentFixture(t,"codex")
    n:=adapter.Profile{Type:"codex",Executable:"/opt/codex",DataRoot:"/var/agenux/data",Environment:[]string{"HOME=/var/agenux/home","CODEX_HOME=/var/agenux/data/"+owner.ID+"/.codex"}}
    profiles:=map[string]ExecutionProfile{owner.ID:{UID:70001,Native:n}}
    if err:=s.wireExecutionProfiles(profiles,"/var/agenux/broker.sock","");err!=nil{t.Fatal(err)}
    peer,_:=connect(t,s,context.Background());c:=rpc(peer);initialized(t,c)
    if got:=errorMessage(t,c.call(t,"terminal.open",map[string]any{}));got!="MFA verification required"{t.Fatal(got)}
    if got:=errorMessage(t,c.call(t,"auth.verify",map[string]string{"code":"invalid"}));got!="MFA verification required"{t.Fatal(got)}
    if string(c.call(t,"auth.verify",map[string]string{"code":codeAt(time.Now())})["result"])!="{}"{t.Fatal("MFA")}
    var info struct{Type,InstanceID,InstanceName string;Capabilities struct{NativePty,ClientTools,DelegatedTasks bool};Methods []string}
    if json.Unmarshal(c.call(t,"agent.info",map[string]any{})["result"],&info)!=nil||info.Type!="codex"||info.InstanceID!=s.config.InstanceID||info.InstanceName!=s.config.InstanceName{t.Fatal("instance identity")}
    if !info.Capabilities.NativePty||info.Capabilities.ClientTools||info.Capabilities.DelegatedTasks||!slices.Contains(info.Methods,"terminal.open"){t.Fatal("capabilities")}
    for _,method:=range []string{"skill.search","skill.install"}{if !slices.Contains(info.Methods,method){t.Fatal(method)}}
    for _,method:=range []string{"session.history","session.import","session.discover","session.external.attach","message/send","task.send","grant.create","delegated.call","composer.catalog"}{
        if slices.Contains(info.Methods,method)||errorMessage(t,c.call(t,method,map[string]any{}))!="METHOD_NOT_SUPPORTED"{t.Fatal(method)}
    }
}

// Real A2X and PTY with a test program. The live CLI protocol is exercised
// separately in execution, never using a provider account in this fixture.
func TestCodexTerminalLifecycle(t *testing.T){
    s,owner:=agentFixture(t,"codex");root:=t.TempDir()
    bin:=filepath.Join(root,"program")
    if err:=os.WriteFile(bin,[]byte("#!/bin/sh\nexec /bin/cat\n"),0700);err!=nil{t.Fatal(err)}
    n:=adapter.Profile{Type:"codex",Executable:bin,DataRoot:root,Environment:[]string{"HOME="+root,"CODEX_HOME="+filepath.Join(root,owner.ID,".codex")}}
    const thread="10000000-0000-7000-8000-000000000003"
    creates,starts:=0,0
    err:=s.wireNative(n,func(context.Context,adapter.Plan)(string,error){creates++;return thread,nil},func(ctx context.Context,p identity.Principal,sid string,plan adapter.Plan,cols,rows int)(execution.ProcessPTY,error){
        starts++
        if p.ID!=owner.ID||plan.NativeID!=thread||!slices.Equal(plan.Args,[]string{"--no-daemon","--sandbox","workspace-write","--ask-for-approval","on-request","resume",thread}){return nil,adapter.ErrBinding}
        if err:=os.MkdirAll(plan.Directory,0700);err!=nil{return nil,err}
        return execution.StartLocalNativePlan(ctx,p,sid,plan,cols,rows)
    });if err!=nil{t.Fatal(err)}
    peer,_:=connect(t,s,context.Background());c:=rpc(peer);authenticated(t,c,time.Now())
    var session struct{SessionID string}
    if json.Unmarshal(c.call(t,"session.open",map[string]any{})["result"],&session)!=nil{t.Fatal("session")}
    sid:=session.SessionID
    open:=func()string{
        var a struct{AttachmentID,RunID string;Epoch uint64}
        if json.Unmarshal(c.call(t,"terminal.open",map[string]any{"sessionId":sid,"mode":"control","cols":80,"rows":24})["result"],&a)!=nil||a.RunID==""{t.Fatal("open")}
        for _,method:=range []string{"terminal.resize","terminal.input","terminal.detach"}{
            params:=map[string]any{"sessionId":sid,"attachmentId":a.AttachmentID,"epoch":a.Epoch}
            if method=="terminal.input"{params["data"]="eAo="}
            if method=="terminal.resize"{params["cols"]=91;params["rows"]=29}
            response:=c.call(t,method,params);if string(response["result"])!="{}"{t.Fatal(method,string(response["error"]))}
        }
        return a.RunID
    }
    run:=open();if open()!=run{t.Fatal("reattach launched a new process")}
    stop:=func(){if string(c.call(t,"session.stop",map[string]string{"sessionId":sid})["result"])!="{}"{t.Fatal("stop")}}
    stop()
    if open()==run||starts!=2||creates!=1{t.Fatal("restart lost binding")}
    stop()
}
