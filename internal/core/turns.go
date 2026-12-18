package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "context"
    "crypto/rand"
    "encoding/json"
    "fmt"
    "strings"
)

type rpcTurn struct{sid string;cancel context.CancelFunc;done chan struct{}}
type nativeTurnFunc func(context.Context,identity.Principal,string,adapter.TurnRequest,func(context.Context,execution.ToolRequest)(execution.ToolResult,error),func(string,string)error)(adapter.TurnResult,error)
func textMessage(raw json.RawMessage)(string,string,error){
    var message struct{Kind,Role,MessageID,ContextID string;Parts []struct{Kind string;Text *string}}
    if json.Unmarshal(raw,&message)!=nil||message.Kind!="message"||message.Role!="user"||message.MessageID==""||len(message.MessageID)>256||len(message.Parts)==0||len(message.Parts)>128{return "","",errTerminalParams}
    parts:=[]string{};for _,part:=range message.Parts{if part.Kind!="text"||part.Text==nil{return "","",errTerminalParams};parts=append(parts,*part.Text)}
    text:=strings.Join(parts,"\n");if strings.TrimSpace(text)==""||len(text)>262144{return "","",errTerminalParams};if message.ContextID!=""&&!identity.ValidPrincipalID(message.ContextID){return "","",session.ErrNotFound};return text,message.ContextID,nil
}
func (s *Server) turnCall(auth *identity.Connection,peer *terminalPeer,method string,p map[string]json.RawMessage)(any,error){
    owner,err:=s.authorize(auth,identity.NativeAccess);if err!=nil{return nil,err};if s.nativeTurn==nil||s.terminals==nil{return nil,errUnsupported}
    request:=adapter.TurnRequest{Catalog:peer.catalog};sid:=stringParam(p,"sessionId")
    if method=="message/send"{
        if len(p)!=1{return nil,errTerminalParams};request.Text,sid,err=textMessage(p["message"]);if err!=nil{return nil,err}
        if sid==""{sid,err=s.sessions.Open(owner);if err!=nil{return nil,err}}else{if _,err=s.sessions.Usable(owner,sid);err!=nil{return nil,err}}
        peer.detach();peer.current=sid
    }else{
        for key:=range p{if key!="sessionId"&&key!="text"&&key!="model"&&key!="images"{return nil,errTerminalParams}}
        request.Text=stringParam(p,"text");if raw:=p["images"];len(raw)>0{if json.Unmarshal(raw,&request.Images)!=nil{return nil,errTerminalParams}};if raw:=p["model"];len(raw)>0&&string(raw)!="null"{if json.Unmarshal(raw,&request.Model)!=nil{return nil,errTerminalParams}}
        if sid!=peer.current{return nil,session.ErrNotFound}
    }
    if adapter.ValidateTurn(&request)!=nil{return nil,errTerminalParams}
    r:=s.terminals;r.mu.Lock();key:=owner.ID+":"+sid
    if _,err=s.sessions.Usable(owner,sid);err!=nil{r.mu.Unlock();return nil,err}
    if exclusive:=r.exclusive[key];exclusive!=""&&exclusive!=peer.id{r.mu.Unlock();return nil,errExclusive}
    if r.turns[key]!=nil{r.mu.Unlock();return nil,errBusy};if job:=r.jobs[key];job!=nil&&!job.Snapshot().Finished{r.mu.Unlock();return nil,errBusy}
    if !s.canStartLocked(){r.mu.Unlock();return nil,errBusy}
    ctx,cancel:=context.WithCancel(s.operationContext(auth));turn:=&rpcTurn{sid:sid,cancel:cancel,done:make(chan struct{})};if r.turns==nil{r.turns=map[string]*rpcTurn{}};r.turns[key]=turn;r.mu.Unlock()
    peer.calls.bindTurn(turn)
    defer func(){cancel();peer.calls.bind(nil);r.mu.Lock();delete(r.turns,key);close(turn.done);r.mu.Unlock()}()
    if s.nativeSlots!=nil{
        if err=s.waitNativeSlot(ctx);err!=nil{return nil,err}
        defer s.releaseNativeSlot()
        if ctx.Err()!=nil{return nil,ctx.Err()}
        checked,e:=s.authorize(auth,identity.NativeAccess);if e!=nil{return nil,e}
        if checked!=owner{return nil,identity.ErrRevoked}
        if _,err=s.sessions.Usable(owner,sid);err!=nil{return nil,err}
    }
    result,err:=s.nativeTurn(ctx,owner,sid,request,func(ctx context.Context,input execution.ToolRequest)(execution.ToolResult,error){return peer.calls.callBound(ctx,nil,turn,sid,input)},func(state,text string)error{data:=map[string]any{"sessionId":sid};if state!=""{data["phase"]=state};if text!=""{data["text"]=text};return peer.notify("task.delta",data)})
    if err!=nil{return nil,err};if method=="task.send"{return result,nil}
    var id [16]byte;if _,err=rand.Read(id[:]);err!=nil{return nil,err};id[6]=(id[6]&15)|64;id[8]=(id[8]&63)|128
    messageID:=fmt.Sprintf("%x-%x-%x-%x-%x",id[:4],id[4:6],id[6:8],id[8:10],id[10:])
    return map[string]any{"kind":"message","role":"agent","messageId":messageID,"contextId":sid,"parts":[]map[string]string{{"kind":"text","text":result.Text}},"metadata":map[string]any{"agenux.mainModelUsage":result.Usage}},nil
}
