package core

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/execution"
    "context"
    "encoding/json"
    "errors"
    "os"
    "path/filepath"
    "testing"
    "time"
)
func TestNativeLauncherRPCBindingAndFailedStartRecovery(t *testing.T){
    s,_:=fixture(t);root:=t.TempDir();program:=filepath.Join(root,"fixture-agent")
    // A native argument fixture, not Pi and not provider-backed. The real PTY
    // executes this file with the exact adapter plan, then uses cat for I/O.
    source:="#!/bin/sh\n[ \"$1\" = /fixture/pi.js ] || exit 91\n[ \"$2\" = -e ] || exit 92\n[ \"$3\" = /fixture/bridge.ts ] || exit 93\n[ \"$4\" = --session ] || exit 94\n[ \"$5\" = \"$PWD/pi.jsonl\" ] || exit 95\nexec /bin/cat\n"
    if err:=os.WriteFile(program,[]byte(source),0700);err!=nil{t.Fatal(err)}
    profile:=adapter.Profile{Type:"pi",Executable:program,PiEntry:"/fixture/pi.js",Bridge:"/fixture/bridge.ts",DataRoot:filepath.Join(root,"data"),Environment:[]string{"TERM=xterm-256color"}}
    attempts:=0;var firstPlan adapter.Plan
    err:=s.wireNative(profile,nil,func(ctx context.Context,owner identity.Principal,sid string,plan adapter.Plan,cols,rows int)(execution.ProcessPTY,error){
        attempts++;if attempts==1{firstPlan=plan;return nil,errors.New("fixture start failed")}
        if plan.NativeID!=firstPlan.NativeID||plan.Directory!=firstPlan.Directory{t.Error("binding changed after launch failure")}
        if err:=os.MkdirAll(plan.Directory,0700);err!=nil{return nil,err}
        return execution.StartLocalNativePlan(ctx,owner,sid,plan,cols,rows)
    });if err!=nil{t.Fatal(err)}
    if err=s.wireNative(profile,nil,execution.StartLocalNativePlan);err!=ErrConfig{t.Fatal("profile replaced",err)}
    peer,_:=connect(t,s,context.Background());c:=rpc(peer);authenticated(t,c,time.Now())
    var selected struct{SessionID string};json.Unmarshal(c.call(t,"session.open",map[string]any{})["result"],&selected)
    params:=map[string]any{"sessionId":selected.SessionID,"mode":"control","cols":80,"rows":24}
    if got:=errorMessage(t,c.call(t,"terminal.open",params));got!="OPERATION_FAILED"{t.Fatal(got)}
    response:=c.call(t,"terminal.open",params);var opened struct{RunID,AttachmentID string;Epoch uint64};json.Unmarshal(response["result"],&opened)
    if opened.RunID==""||attempts!=2{t.Fatal(attempts,string(response["error"]))}
    response=c.call(t,"terminal.input",map[string]any{"sessionId":selected.SessionID,"attachmentId":opened.AttachmentID,"epoch":opened.Epoch,"data":"eAo="});if string(response["result"])!="{}"{t.Fatal(string(response["error"]))}
    response=c.call(t,"session.stop",map[string]any{"sessionId":selected.SessionID});if string(response["result"])!="{}"{t.Fatal(string(response["error"]))}
}
