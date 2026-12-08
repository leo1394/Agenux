package core

import (
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "context"
    "encoding/json"
    "testing"
    "time"
)
func TestTextMessageRejectsNonTextAndBadContext(t *testing.T){
    for _,raw:=range []string{`null`,`{"kind":"message","role":"user","messageId":"x","parts":[{"kind":"file","text":"x"}]}`,`{"kind":"message","role":"user","messageId":"x","parts":[{"kind":"text","text":" "}]}`} {if _,_,err:=textMessage(json.RawMessage(raw));err==nil{t.Fatal("invalid message accepted")}}
}
func TestNativeTurnBlocksPTYAndCancelsOnDisconnect(t *testing.T){
    s,owner:=terminalFixture(t);entered:=make(chan struct{});ended:=make(chan struct{})
    s.nativeTurn=func(ctx context.Context,p identity.Principal,sid string,request execution.PiTurnRequest,tool func(context.Context,execution.ToolRequest)(execution.ToolResult,error),delta func(string,string)error)(execution.PiTurnResult,error){close(entered);<-ctx.Done();close(ended);return execution.PiTurnResult{},execution.ErrPiTurn}
    aPeer,done:=connect(t,s,context.Background());a:=rpc(aPeer);now:=time.Now();authenticated(t,a,now)
    var selected struct{SessionID string};json.Unmarshal(a.call(t,"session.open",map[string]any{})["result"],&selected)
    bPeer,_:=connect(t,s,context.Background());b:=rpc(bPeer);authenticated(t,b,now.Add(30*time.Second));b.call(t,"session.resume",map[string]string{"sessionId":selected.SessionID})
    request,_:=json.Marshal(map[string]any{"jsonrpc":"2.0","id":99,"method":"task.send","params":map[string]string{"sessionId":selected.SessionID,"text":"fixed"}});aPeer.Write(append(request,'\n'));select{case <-entered:case <-time.After(3*time.Second):t.Fatal("turn not entered")}
    if got:=errorMessage(t,b.call(t,"terminal.open",map[string]any{"sessionId":selected.SessionID,"mode":"view","cols":80,"rows":24}));got!="Session busy"{t.Fatal(got)}
    if got:=errorMessage(t,b.call(t,"session.delete",map[string]string{"sessionId":selected.SessionID}));got!="Session busy"{t.Fatal(got)}
    aPeer.Close();select{case <-ended:case <-time.After(3*time.Second):t.Fatal("turn survived owner EOF")};select{case <-done:case <-time.After(3*time.Second):t.Fatal("connection stuck")}
    s.terminals.mu.Lock();remaining:=len(s.terminals.turns);s.terminals.mu.Unlock();if remaining!=0{t.Fatal("reservation leaked")};if _,err:=s.sessions.Find(owner,selected.SessionID);err!=nil{t.Fatal("disconnect deleted session")}
}
func TestA2ATextReplyUsesAuthenticatedSession(t *testing.T){
    s,owner:=terminalFixture(t);s.nativeTurn=func(ctx context.Context,p identity.Principal,sid string,request execution.PiTurnRequest,tool func(context.Context,execution.ToolRequest)(execution.ToolResult,error),delta func(string,string)error)(execution.PiTurnResult,error){if p.ID!=owner.ID||request.Text!="fixed"{t.Fatal("wrong turn scope")};return execution.PiTurnResult{Text:"answer",Usage:json.RawMessage(`{"input":1}`)},nil}
    peer,_:=connect(t,s,context.Background());c:=rpc(peer);authenticated(t,c,time.Now());response:=c.call(t,"message/send",map[string]any{"message":map[string]any{"kind":"message","role":"user","messageId":"fixed","parts":[]map[string]string{{"kind":"text","text":"fixed"}}}})
    var reply struct{Role,ContextID string;Parts []struct{Text string}};if json.Unmarshal(response["result"],&reply)!=nil||reply.Role!="agent"||len(reply.Parts)!=1||reply.Parts[0].Text!="answer"{t.Fatal("bad reply",string(response["error"]))};if _,err:=s.sessions.Find(owner,reply.ContextID);err!=nil{t.Fatal(err)}
}

func TestSameConnectionCancellationDoesNotWaitBehindTurn(t *testing.T){
    s,_:=terminalFixture(t);entered:=make(chan struct{})
    s.nativeTurn=func(ctx context.Context,p identity.Principal,sid string,request execution.PiTurnRequest,tool func(context.Context,execution.ToolRequest)(execution.ToolResult,error),delta func(string,string)error)(execution.PiTurnResult,error){close(entered);<-ctx.Done();return execution.PiTurnResult{},execution.ErrPiTurn}
    peer,done:=connect(t,s,context.Background());c:=rpc(peer);authenticated(t,c,time.Now());var selected struct{SessionID string};json.Unmarshal(c.call(t,"session.open",map[string]any{})["result"],&selected)
    send:=func(id int,method string,params any){raw,_:=json.Marshal(map[string]any{"jsonrpc":"2.0","id":id,"method":method,"params":params});if _,err:=peer.Write(append(raw,'\n'));err!=nil{t.Fatal(err)}}
    send(40,"task.send",map[string]string{"sessionId":selected.SessionID,"text":"fixed"});select{case <-entered:case <-time.After(3*time.Second):t.Fatal("turn did not start")}
    send(41,"task.cancel",map[string]string{"sessionId":selected.SessionID});peer.SetReadDeadline(time.Now().Add(4*time.Second));seen:=map[string]bool{}
    for len(seen)<2{response,err:=c.reader.Read();if err!=nil{t.Fatal("cancellation stalled",err)};id:=string(response["id"]);if id!="40"&&id!="41"{t.Fatal("wrong correlation")};if id=="41"&&string(response["result"])!="{}"{t.Fatal("cancel refused",string(response["error"]))};seen[id]=true}
    peer.Close();select{case <-done:case <-time.After(3*time.Second):t.Fatal("reader leaked")}
}
