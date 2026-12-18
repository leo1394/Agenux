//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "agenux-cli/internal/store"
    "context"
    "net"
    "net/http"
    "os"
    "path/filepath"
    "testing"
    "time"
)

// Explicit opt-in real package probe. No provider credentials, model prompt,
// built-in tools or production state are used. This is not UID isolation proof.
func TestInstalledPiNativeStart(t *testing.T){
    bun,entry,bridge:=os.Getenv("AGENUX_TEST_BUN"),os.Getenv("AGENUX_TEST_PI_ENTRY"),os.Getenv("AGENUX_TEST_PI_BRIDGE")
    if bun==""||entry==""||bridge==""{t.Skip("explicit installed Pi paths required")}
    root:=t.TempDir();home:=filepath.Join(root,"control");os.Mkdir(home,0700)
    state,err:=store.OpenCandidate(home);if err!=nil{t.Fatal(err)};defer state.Close()
    repo,err:=session.New(state,"00000000-0000-4000-8000-000000000001");if err!=nil{t.Fatal(err)}
    owner:=identity.Principal{ID:"00000000-0000-4000-8000-000000000002",Username:"fixture"};sid,err:=repo.Open(owner);if err!=nil{t.Fatal(err)}
    socketDir,err:=os.MkdirTemp(socketTestRoot(),"ag-pi-");if err!=nil{t.Fatal(err)};defer os.RemoveAll(socketDir)
    socket:=filepath.Join(socketDir,"ready.sock");listener,err:=net.Listen("unix",socket);if err!=nil{t.Fatal(err)};os.Chmod(socket,0600)
    ready:=make(chan struct{},1)
    server:=&http.Server{ReadHeaderTimeout:time.Second,Handler:http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){if r.Method!="POST"||r.URL.Path!="/ready"{w.WriteHeader(403);return};select{case ready<-struct{}{}:default:};w.WriteHeader(200)})}
    go server.Serve(listener);defer server.Close()
    agentHome:=filepath.Join(root,"agent-home");os.Mkdir(agentHome,0700)
    profile:=adapter.Profile{Type:"pi",Executable:bun,PiEntry:entry,Bridge:bridge,DataRoot:filepath.Join(root,"data"),Environment:[]string{"HOME="+agentHome,"PI_CODING_AGENT_DIR="+filepath.Join(agentHome,"pi"),"PI_OFFLINE=1","TERM=xterm-256color","PATH=/usr/bin:/bin"}}
    native,err:=adapter.New(state,repo,profile,nil);if err!=nil{t.Fatal(err)}
    launcher,err:=NewNativeLauncher(native,func(ctx context.Context,owner identity.Principal,sid string,plan adapter.Plan,cols,rows int)(ProcessPTY,error){
        if err:=os.MkdirAll(plan.Directory,0700);err!=nil{return nil,err}
        // Test-only private readiness endpoint. Production requires an isolated
        // authenticated per-run channel; this fixture is not that boundary.
        plan.Environment=append(plan.Environment,"AGENUX_TOOL_SOCKET="+socket)
        return StartLocalNativePlan(ctx,owner,sid,plan,cols,rows)
    });if err!=nil{t.Fatal(err)}
    job,err:=launcher.Start(context.Background(),owner,sid,80,24,"[]");if err!=nil{t.Fatal(err)}
    defer func(){ctx,cancel:=context.WithTimeout(context.Background(),time.Second);defer cancel();job.Shutdown(ctx)}()
    select{case <-ready:case <-job.Done():t.Fatal("Pi exited before session_start");case <-time.After(20*time.Second):t.Fatal("Pi readiness timeout")}
    if snap:=job.Snapshot();snap.Finished||snap.Attachments!=0{t.Fatal(snap)}
    t.Log("real Pi session_start received; zero terminal attachments; no model input")
}
