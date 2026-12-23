package core

import (
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "context"
    "encoding/json"
    "os/exec"
    "testing"
    "time"
)

func terminalFixture(t *testing.T)(*Server,identity.Principal){
    s,p:=fixture(t);dir:=t.TempDir()
    s.terminals=&terminalRegistry{jobs:map[string]*execution.Managed{},launch:func(ctx context.Context,owner identity.Principal,sid string,cols,rows int,catalog string)(*execution.Managed,error){
        cmd:=exec.Command("/bin/cat");cmd.Dir=dir;cmd.Env=[]string{"TERM=xterm-256color"}
        pty,err:=execution.StartLocalPTY(cmd,cols,rows);if err!=nil{return nil,err}
        job,err:=execution.Manage(pty,catalog);if err!=nil{pty.Stop();pty.Wait();return nil,err};job.Ready();return job,nil
    }}
    return s,p
}
func TestTerminalRPCScopeDetachAndStop(t *testing.T){
    s,owner:=terminalFixture(t);peer,done:=connect(t,s,context.Background());c:=rpc(peer)
    if got:=errorMessage(t,c.call(t,"terminal.open",map[string]any{}));got!="Initialize first"{t.Fatal(got)}
    now:=time.Now();authenticated(t,c,now)
    response:=c.call(t,"session.open",map[string]any{});var selected struct{SessionID string};json.Unmarshal(response["result"],&selected)
    foreign:=owner;foreign.ID="00000000-0000-4000-8000-000000000099";fid,err:=s.sessions.Open(foreign);if err!=nil{t.Fatal(err)}
    for _,id:=range []string{fid,"00000000-0000-4000-8000-000000000098"}{if got:=errorMessage(t,c.call(t,"terminal.open",map[string]any{"sessionId":id,"mode":"view","cols":80,"rows":24}));got!="SESSION_NOT_FOUND"{t.Fatal(got)}}
    response=c.call(t,"terminal.open",map[string]any{"sessionId":selected.SessionID,"mode":"control","cols":80,"rows":24})
    var attached struct{AttachmentID string;Epoch uint64;RunID string};if json.Unmarshal(response["result"],&attached)!=nil||attached.AttachmentID==""{t.Fatal("open failed",string(response["error"]))}
    if got:=errorMessage(t,c.call(t,"terminal.input",map[string]any{"sessionId":selected.SessionID,"attachmentId":"spoof","epoch":attached.Epoch,"data":"eAo="}));got!="SESSION_NOT_FOUND"{t.Fatal(got)}
    if got:=errorMessage(t,c.call(t,"terminal.input",map[string]any{"sessionId":selected.SessionID,"attachmentId":attached.AttachmentID,"epoch":nil,"data":"eAo="}));got!="INVALID_TERMINAL_PARAMS"{t.Fatal(got)}
    if got:=errorMessage(t,c.call(t,"session.delete",map[string]any{"sessionId":selected.SessionID}));got!="Session busy"{t.Fatal(got)}
    peer.Close();select{case <-done:case <-time.After(5*time.Second):t.Fatal("EOF detach hung")}
    job:=s.terminals.jobs[owner.ID+":"+selected.SessionID];if snap:=job.Snapshot();snap.Attachments!=0||snap.Finished{t.Fatal("EOF killed execution",snap)}
    peer2,_:=connect(t,s,context.Background());second:=rpc(peer2);authenticated(t,second,now.Add(30*time.Second))
    second.call(t,"session.resume",map[string]any{"sessionId":selected.SessionID})
    response=second.call(t,"terminal.open",map[string]any{"sessionId":selected.SessionID,"mode":"view","cols":80,"rows":24})
    var resumed struct{AttachmentID string;RunID string;Epoch uint64};json.Unmarshal(response["result"],&resumed)
    if resumed.RunID!=attached.RunID||resumed.AttachmentID==attached.AttachmentID{t.Fatal("binding changed incorrectly")}
    if got:=errorMessage(t,second.call(t,"terminal.input",map[string]any{"sessionId":selected.SessionID,"attachmentId":resumed.AttachmentID,"epoch":resumed.Epoch,"data":"eAo="}));got!="READ_ONLY_ATTACHMENT"{t.Fatal(got)}
    response=second.call(t,"session.stop",map[string]any{"sessionId":selected.SessionID});if string(response["result"])!="{}"{t.Fatal(string(response["error"]))}
    response=second.call(t,"session.delete",map[string]any{"sessionId":selected.SessionID});if string(response["result"])!="{}"{t.Fatal(string(response["error"]))}
}

func TestTerminalRPCReconnectLargeReplay(t *testing.T){
    s,_:=terminalFixture(t);peer,done:=connect(t,s,context.Background());c:=rpc(peer);now:=time.Now();authenticated(t,c,now)
    var selected struct{SessionID string}
    if err:=json.Unmarshal(c.call(t,"session.open",map[string]any{})["result"],&selected);err!=nil{t.Fatal(err)}
    sid:=selected.SessionID
    open:=map[string]any{"sessionId":sid,"mode":"control","cols":80,"rows":24}
    var first struct{AttachmentID,RunID string;Epoch uint64}
    if err:=json.Unmarshal(c.call(t,"terminal.open",open)["result"],&first);err!=nil{t.Fatal(err)}
    resize:=map[string]any{"sessionId":sid,"attachmentId":first.AttachmentID,"epoch":first.Epoch,"rows":24}
    for i:=0;i<320;i++{
        resize["cols"]=81+i%2
        if result:=c.call(t,"terminal.resize",resize);result["result"]==nil{t.Fatal(i,string(result["error"]))}
    }
    peer.Close();select{case <-done:case <-time.After(5*time.Second):t.Fatal("EOF detach hung")}
    remote,_:=connect(t,s,context.Background());next:=rpc(remote);authenticated(t,next,now.Add(30*time.Second))
    if result:=next.call(t,"session.resume",map[string]string{"sessionId":sid});result["result"]==nil{t.Fatal(string(result["error"]))}
    // Notifications can arrive before the RPC response. Check every frame,
    // including the new geometry published by the second open.
    remote.SetDeadline(time.Now().Add(5*time.Second))
    if err:=json.NewEncoder(remote).Encode(map[string]any{"jsonrpc":"2.0","id":99,"method":"terminal.open","params":open});err!=nil{t.Fatal(err)}
    opened:=false;seq:=0
    for !opened||seq<321{
        msg,err:=next.reader.Read();if err!=nil{t.Fatal(seq,err)}
        if string(msg["id"])=="99"{
            var r struct{RunID,Role string;FirstSeq,LastSeq int}
            if json.Unmarshal(msg["result"],&r)!=nil||r.RunID!=first.RunID||r.Role!="control"||r.FirstSeq!=1||r.LastSeq!=320{t.Fatal(r,string(msg["error"]))}
            opened=true
        }else if string(msg["method"])==`"terminal.data"`{
            var frame struct{RunID string;Seq,Cols int}
            seq++;cols:=81+(seq-1)%2;if seq==321{cols=80}
            if json.Unmarshal(msg["params"],&frame)!=nil||frame.RunID!=first.RunID||frame.Seq!=seq||frame.Cols!=cols{t.Fatal(seq,frame)}
        }
    }
    if result:=next.call(t,"session.stop",map[string]string{"sessionId":sid});result["result"]==nil{t.Fatal(string(result["error"]))}
}

func TestTerminalRPCOccupiedViewAndTakeover(t *testing.T){
    s,_:=terminalFixture(t);aPeer,_:=connect(t,s,context.Background());a:=rpc(aPeer);now:=time.Now();authenticated(t,a,now)
    var opened struct{SessionID string};json.Unmarshal(a.call(t,"session.open",map[string]any{})["result"],&opened)
    var first struct{AttachmentID string;Epoch uint64;Role string}
    json.Unmarshal(a.call(t,"terminal.open",map[string]any{"sessionId":opened.SessionID,"mode":"control","cols":80,"rows":24})["result"],&first)
    bPeer,_:=connect(t,s,context.Background());b:=rpc(bPeer);authenticated(t,b,now.Add(30*time.Second));b.call(t,"session.resume",map[string]any{"sessionId":opened.SessionID})
    var second struct{AttachmentID string;Epoch uint64;Role string;Cols,Rows int}
    json.Unmarshal(b.call(t,"terminal.open",map[string]any{"sessionId":opened.SessionID,"mode":"control","cols":100,"rows":30})["result"],&second)
    if second.Role!="view"||second.Cols!=80||second.Rows!=24{t.Fatal(second)}
    result:=b.call(t,"terminal.control.acquire",map[string]any{"sessionId":opened.SessionID,"attachmentId":second.AttachmentID,"expectedEpoch":second.Epoch,"takeover":true})
    var taken struct{Role string;Epoch uint64};json.Unmarshal(result["result"],&taken)
    if taken.Role!="control"||taken.Epoch!=first.Epoch+1{t.Fatal(taken,string(result["error"]))}
    if got:=errorMessage(t,a.call(t,"terminal.input",map[string]any{"sessionId":opened.SessionID,"attachmentId":first.AttachmentID,"epoch":first.Epoch,"data":"eAo="}));got!="STALE_CONTROL"{t.Fatal(got)}
    if got:=errorMessage(t,a.call(t,"terminal.input",map[string]any{"sessionId":opened.SessionID,"attachmentId":first.AttachmentID,"epoch":taken.Epoch,"data":"eAo="}));got!="READ_ONLY_ATTACHMENT"{t.Fatal(got)}
    result=b.call(t,"terminal.resize",map[string]any{"sessionId":opened.SessionID,"attachmentId":second.AttachmentID,"epoch":taken.Epoch,"cols":100,"rows":30})
    if string(result["result"])!="{}"{t.Fatal(string(result["error"]))}
}

func TestExclusiveSessionObserverCannotInterruptOwner(t *testing.T){
    s,_:=terminalFixture(t);aPeer,done:=connect(t,s,context.Background());a:=rpc(aPeer)
    now:=time.Now();authenticated(t,a,now)
    var selected struct{SessionID,RecoveryToken string}
    if err:=json.Unmarshal(a.call(t,"session.open",map[string]bool{"exclusive":true})["result"],&selected);err!=nil{t.Fatal(err)}
    sid:=selected.SessionID
    bPeer,_:=connect(t,s,context.Background());b:=rpc(bPeer);authenticated(t,b,now.Add(30*time.Second))
    b.call(t,"session.resume",map[string]string{"sessionId":sid})
    open:=map[string]any{"sessionId":sid,"mode":"control","cols":80,"rows":24}
    if msg:=errorMessage(t,b.call(t,"terminal.open",open));msg!="SESSION_OBSERVE_ONLY"{t.Fatal(msg)}
    var owner,viewer struct{Role,AttachmentID string;Epoch uint64;ObserveOnly bool}
    if err:=json.Unmarshal(a.call(t,"terminal.open",open)["result"],&owner);err!=nil||owner.Role!="control"{t.Fatal(owner,err)}
    if err:=json.Unmarshal(b.call(t,"terminal.open",open)["result"],&viewer);err!=nil||viewer.Role!="view"||!viewer.ObserveOnly{t.Fatal(viewer,err)}
    params:=map[string]any{"sessionId":sid,"attachmentId":viewer.AttachmentID,"expectedEpoch":viewer.Epoch,"takeover":true}
    if result:=b.call(t,"terminal.read",params);result["result"]==nil{t.Fatal(result)}
    for _,method:=range []string{"terminal.control.acquire","terminal.input","terminal.resize","session.stop","session.archive","session.delete","session.rename"}{
        if msg:=errorMessage(t,b.call(t,method,params));msg!="SESSION_OBSERVE_ONLY"{t.Fatalf("%s: %s",method,msg)}
    }
    released:=a.call(t,"terminal.control.release",map[string]any{"sessionId":sid,"attachmentId":owner.AttachmentID,"epoch":owner.Epoch})
    if released["result"]==nil{t.Fatal(released)}
    params["expectedEpoch"]=owner.Epoch+1;params["takeover"]=false
    if msg:=errorMessage(t,b.call(t,"terminal.control.acquire",params));msg!="SESSION_OBSERVE_ONLY"{t.Fatal(msg)}
    proof:=map[string]string{"sessionId":sid,"recoveryToken":selected.RecoveryToken}
    if len(selected.RecoveryToken)!=43{t.Fatal("missing recovery credential")}
    if msg:=errorMessage(t,b.call(t,"session.recover",proof));msg!="SESSION_OBSERVE_ONLY"{t.Fatal(msg)}
    aPeer.Close();<-done
    if msg:=errorMessage(t,b.call(t,"session.stop",params));msg!="SESSION_OBSERVE_ONLY"{t.Fatal(msg)}
    if msg:=errorMessage(t,b.call(t,"session.recover",map[string]string{"sessionId":sid,"recoveryToken":sid}));msg!="SESSION_OBSERVE_ONLY"{t.Fatal(msg)}
    var rotated struct{SessionID,RecoveryToken string}
    if err:=json.Unmarshal(b.call(t,"session.recover",proof)["result"],&rotated);err!=nil||rotated.SessionID!=sid||len(rotated.RecoveryToken)!=43||rotated.RecoveryToken==selected.RecoveryToken{t.Fatal("recovery did not rotate")}
    if err:=json.Unmarshal(b.call(t,"terminal.open",open)["result"],&owner);err!=nil||owner.Role!="control"{t.Fatal("control not restored")}

}
