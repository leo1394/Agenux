package core

import (
    "agenux-cli/internal/terminal"
    "context"
    "encoding/base64"
    "encoding/json"
    "os"
    "os/exec"
    "path/filepath"
    "slices"
    "strings"
    "testing"
    "time"
)

func TestViewportRPC(t *testing.T){
    t.Setenv("AGENUX_DISABLE_VIEWPORT","0")
    s,_:=terminalFixture(t)
    peer,_:=connect(t,s,context.Background());c:=rpc(peer);now:=time.Now();authenticated(t,c,now)
    var selected struct{SessionID string}
    if err:=json.Unmarshal(c.call(t,"session.open",map[string]bool{"exclusive":true})["result"],&selected);err!=nil{t.Fatal(err)}
    sid:=selected.SessionID
    open:=map[string]any{"sessionId":sid,"mode":"control","cols":40,"rows":4,"viewportVersion":1}
    attach:=func(c *rpcClient)terminal.OpenResult{
        t.Helper();var a terminal.OpenResult
        reply:=c.call(t,"terminal.open",open)
        if json.Unmarshal(reply["result"],&a)!=nil||a.ViewportVersion!=1{t.Fatal("open",string(reply["error"]))}
        return a
    }
    owner:=attach(c)
    second,_:=connect(t,s,context.Background());viewer:=rpc(second);authenticated(t,viewer,now.Add(30*time.Second))
    viewer.call(t,"session.resume",map[string]string{"sessionId":sid})
    a:=attach(viewer)
    if a.RunID!=owner.RunID||a.Role!="view"{t.Fatal(a)}
    params:=map[string]any{"sessionId":sid,"attachmentId":a.AttachmentID,"runId":a.RunID}
    if got:=errorMessage(t,c.call(t,"terminal.snapshot",params));got!="SESSION_NOT_FOUND"{t.Fatal(got)}
    if got:=errorMessage(t,viewer.call(t,"terminal.resize",params));got!="SESSION_OBSERVE_ONLY"{t.Fatal(got)}
    data:=base64.StdEncoding.EncodeToString([]byte("one\ntwo\nthree\nfour\nfive\nsix\n"))
    if r:=c.call(t,"terminal.input",map[string]any{"sessionId":sid,"attachmentId":owner.AttachmentID,"epoch":owner.Epoch,"data":data});r["error"]!=nil{t.Fatal(string(r["error"]))}
    for{
        event,err:=viewer.reader.Read();if err!=nil{t.Fatal(err)}
        if string(event["method"])=="\"terminal.data\""{t.Fatal("viewport received raw bytes")}
        if string(event["method"])!="\"terminal.changed\""{continue}
        var screen terminal.Screen
        reply:=viewer.call(t,"terminal.snapshot",params)
        if err=json.Unmarshal(reply["result"],&screen);err!=nil{t.Fatal(err,string(reply["error"]))}
        if screen.Full&&screen.NextLine>1{break}
    }
    var h terminal.History
    if err:=json.Unmarshal(viewer.call(t,"terminal.scrollback",params)["result"],&h);err!=nil||len(h.Lines)==0||h.Lines[0].Text!="one"{t.Fatal(h,err)}
    params["runId"]="invalid"
    if viewer.call(t,"terminal.scrollback",params)["error"]==nil{t.Fatal("foreign run")}
    params["runId"]=a.RunID
    viewer.call(t,"terminal.detach",params)
    if got:=errorMessage(t,viewer.call(t,"terminal.snapshot",params));got!="SESSION_NOT_FOUND"{t.Fatal(got)}
    c.call(t,"session.stop",map[string]string{"sessionId":sid})
}

func TestViewportDisabled(t *testing.T){
    t.Setenv("AGENUX_DISABLE_VIEWPORT","1")
    s,_:=terminalFixture(t)
    if s.terminalCapabilities()["viewportVersion"]!=nil||slices.Contains(s.advertisedMethods(),"terminal.snapshot"){t.Fatal("advertised disabled capability")}
    peer,_:=connect(t,s,context.Background());c:=rpc(peer);authenticated(t,c,time.Now())
    var selected struct{SessionID string}
    json.Unmarshal(c.call(t,"session.open",map[string]any{})["result"],&selected)
    r:=c.call(t,"terminal.open",map[string]any{"sessionId":selected.SessionID,"mode":"control","cols":40,"rows":4,"viewportVersion":1})
    var a terminal.OpenResult
    if json.Unmarshal(r["result"],&a)!=nil||a.ViewportVersion!=0{t.Fatal("legacy negotiation")}
    c.call(t,"session.stop",map[string]string{"sessionId":selected.SessionID})
}

// Optional integration with a trusted local Janus checkout. No SSH, production
// agents, or external credentials are involved. Neither checkout is rewritten.
func TestViewportJanus(t *testing.T){
    dir:=os.Getenv("AGENUX_JANUS_SOURCE")
    if dir==""{t.Skip("set AGENUX_JANUS_SOURCE to run Janus interoperability")}
    t.Setenv("AGENUX_DISABLE_VIEWPORT","0")
    root,err:=filepath.Abs(dir);if err!=nil{t.Fatal(err)}
    src,err:=filepath.Abs("testdata/viewport/client_test.go");if err!=nil{t.Fatal(err)}
    tmp:=t.TempDir();overlay:=filepath.Join(tmp,"overlay.json");binary:=filepath.Join(tmp,"client.test")
    data,_:=json.Marshal(map[string]any{"Replace":map[string]string{filepath.Join(root,"internal/a2x/agenux_contract_test.go"):src}})
    if err=os.WriteFile(overlay,data,0600);err!=nil{t.Fatal(err)}
    ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
    cmd:=exec.CommandContext(ctx,"go","test","-mod=readonly","-c","-overlay",overlay,"-o",binary,"./internal/a2x");cmd.Dir=root
    if out,err:=cmd.CombinedOutput();err!=nil{t.Fatalf("%v %s",err,out)}
    s,_:=terminalFixture(t);peer,_:=connect(t,s,ctx)
    fd,err:=peer.File();if err!=nil{t.Fatal(err)};defer fd.Close()
    other,_:=connect(t,s,ctx)
    viewer,err:=other.File();if err!=nil{t.Fatal(err)};defer viewer.Close()
    cmd=exec.CommandContext(ctx,binary,"-test.run=^TestAgenuxViewportPeer$","-test.v")
    now:=time.Now()
    cmd.ExtraFiles=[]*os.File{fd,viewer};cmd.Stdin=strings.NewReader(codeAt(now)+" "+codeAt(now.Add(30*time.Second)))
    if out,err:=cmd.CombinedOutput();err!=nil||!strings.Contains(string(out),"--- PASS: TestAgenuxViewportPeer"){t.Fatalf("%v %s",err,out)}
}
