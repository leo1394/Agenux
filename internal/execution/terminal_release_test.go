package execution

import (
    agentruntime "agenux-cli/internal/runtime"
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "context"
    "encoding/json"
    "os"
    "path/filepath"
    "testing"
    "time"
)

var terminals=[]string{"claude-code","deepseek-harness","antigravity","grok-build","kimi-code","codebuddy","zcode"}

func TestTerminalUserPTY(t *testing.T){
    for _,kind:=range terminals{
        t.Run(kind,func(t *testing.T){
            root,err:=filepath.EvalSymlinks(t.TempDir());if err!=nil{t.Fatal(err)}
            if err=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
            for _,name:=range []string{"home","work","state","user","sessions"}{
                if err=os.Mkdir(filepath.Join(root,name),0700);err!=nil{t.Fatal(err)}
            }
            bin:=filepath.Join(root,"fixture")
            script:="#!/bin/sh\n[ -t 0 ] || exit 1\nprintf '%s' \"$*\" > args\n"
            if err=os.WriteFile(bin,[]byte(script),0700);err!=nil{t.Fatal(err)}
            p:=adapter.UserProfile{Type:kind,Root:root,Executable:"fixture"}
            plan,err:=p.Plan(testBindingID);if err!=nil{t.Fatal(err)}
            child,err:=StartLocalNativePlan(context.Background(),identity.Principal{},testBindingID,plan,80,24)
            if err!=nil{t.Fatal(err)}
            defer child.Close()
            select{case <-child.Done():case <-time.After(5*time.Second):child.Stop();t.Fatal("PTY launch timeout")}
            if err=child.Wait();err!=nil{t.Fatal(err)}
            args,err:=os.ReadFile(filepath.Join(root,"sessions",testBindingID,"args"))
            if err!=nil||string(args)!=adapter.Lookup(kind).CLI.Subcommand{t.Fatal("terminal arguments",err)}
        })
    }
}

func TestTerminalIsolation(t *testing.T){
    for _,kind:=range terminals{
        d:=isolationFixture()
        n:=d.Profiles[0].Native;n.Type=kind;n.Executable="/opt/"+kind
        d.Profiles[0].Native=n
        data,_:=json.Marshal(d);if _,err:=parseIsolation(data);err!=nil{t.Fatal(kind,err)}
        principal:=d.Profiles[0].Principal
        id:="00000000-0000-4000-8000-000000000002"
        args,err:=adapter.Lookup(kind).Arguments(n,principal,id,id);if err!=nil{t.Fatal(err)}
        plan:=adapter.Plan{Executable:n.Executable,Environment:n.Environment,Args:args,Principal:principal,Session:id,NativeID:id,Directory:executionCWD(n.DataRoot,principal,id,"")}
        if _,err=nativePlanArguments(n,principal,id,plan);err!=nil{t.Fatal(kind,err)}
        plan.Args=[]string{"--resume","--last"}
        if _,err=nativePlanArguments(n,principal,id,plan);err==nil{t.Fatal("injected arguments",kind)}
        b,err:=agentruntime.BindingFor("terminal",testBindingID,997,[]adapter.Profile{n})
        if err!=nil||b.Agent!=kind||b.Executable!=n.Executable{t.Fatal("missing HTTPS reference",kind,err)}
        app,err:=adapter.Lookup(kind).TextArgs("configured","");if err!=nil{t.Fatal(err)}
        plan.Args=app
        if _,err=nativePlanArguments(n,principal,id,plan);err==nil{t.Fatal("application arguments in native terminal",kind)}
    }
}

