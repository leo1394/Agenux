package core

import (
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/transport/a2x"
    "context"
    "crypto/rand"
    "encoding/hex"
    "encoding/json"
    "errors"
    "strings"
    "sync"
    "time"
)

var errClientTool=errors.New("CLIENT_TOOL_UNAVAILABLE")
type toolReply struct{result execution.ToolResult;err error}
type clientCalls struct{
    mu sync.Mutex
    prefix string
    next uint64
    pending map[string]chan toolReply
    bound *execution.Managed
    turnStarted chan struct{}
    turn *rpcTurn
    send a2x.Outbound
    server *Server
    auth *identity.Connection
}
func(s *Server)newClientCalls(auth *identity.Connection,send func(any)error)(*clientCalls,error){
    var nonce [16]byte;if _,err:=rand.Read(nonce[:]);err!=nil{return nil,err}
    return &clientCalls{server:s,turnStarted:make(chan struct{},1),prefix:"tool-"+hex.EncodeToString(nonce[:])+"-",pending:map[string]chan toolReply{},send:send,auth:auth},nil
}
func(c *clientCalls)authority()*Server{c.mu.Lock();defer c.mu.Unlock();return c.server}
func (c *clientCalls) bind(job *execution.Managed){
    c.mu.Lock();defer c.mu.Unlock()
    for id,reply:=range c.pending{reply<-toolReply{err:errClientTool};delete(c.pending,id)};c.bound=job;c.turn=nil
}
func (c *clientCalls) bindTurn(turn *rpcTurn){
    c.bind(nil);c.mu.Lock();c.turn=turn;c.mu.Unlock()
    select{case c.turnStarted<-struct{}{}:default:}
}
func (c *clientCalls) inTurn()bool{
    c.mu.Lock();defer c.mu.Unlock();return c.turn!=nil
}
func (c *clientCalls) call(ctx context.Context,job *execution.Managed,request execution.ToolRequest)(execution.ToolResult,error){return c.callBound(ctx,job,nil,"",request)}
func (c *clientCalls) callBound(ctx context.Context,job *execution.Managed,turn *rpcTurn,sid string,request execution.ToolRequest)(execution.ToolResult,error){
    if _,err:=c.authority().authorize(c.auth,identity.CallClientTool);err!=nil{return execution.ToolResult{},errClientTool}
    c.mu.Lock()
    if (turn==nil&&(c.bound!=job||job==nil)||turn!=nil&&c.turn!=turn)||len(c.pending)>=64||c.next>=9007199254740991{c.mu.Unlock();return execution.ToolResult{},errClientTool}
    c.next++;suffix,_:=json.Marshal(c.next);id:=c.prefix+string(suffix);reply:=make(chan toolReply,1);c.pending[id]=reply
    params:=map[string]any{"name":request.Name,"arguments":request.Arguments};if sid!=""{params["sessionId"]=sid}
    sendErr:=c.send.Call(id,"clientTool.call",params)
    if sendErr!=nil{delete(c.pending,id)};c.mu.Unlock()
    defer func(){c.mu.Lock();delete(c.pending,id);c.mu.Unlock()}()
    if sendErr!=nil{return execution.ToolResult{},errClientTool}
    select{case result:=<-reply:return result.result,result.err;case <-ctx.Done():return execution.ToolResult{},errClientTool;case <-c.auth.Context().Done():return execution.ToolResult{},errClientTool}
}
func (c *clientCalls) response(packet map[string]json.RawMessage)error{
    var id string;if json.Unmarshal(packet["id"],&id)!=nil||!strings.HasPrefix(id,c.prefix){return errClientTool}
    result,hasResult:=packet["result"];_,hasError:=packet["error"];if hasResult==hasError{return errClientTool}
    reply:=toolReply{err:errClientTool}
    if hasResult&&len(result)<=65536{
        var value execution.ToolResult;if json.Unmarshal(result,&value)==nil&&value.Content!=nil{reply=toolReply{result:value}}
    }
    c.mu.Lock();defer c.mu.Unlock();if waiting:=c.pending[id];waiting!=nil{delete(c.pending,id);waiting<-reply};return nil
}
// The run captures the original controller attachment. Never forward a failed
// call to a replacement controller, even if that controller has the same tools.
func (s *Server) dispatchTool(ctx context.Context,owner identity.Principal,sid,attachment string,request execution.ToolRequest)(execution.ToolResult,error){
    r:=s.terminals;if r==nil{return execution.ToolResult{},errClientTool}
    r.mu.Lock();job:=r.jobs[owner.ID+":"+sid];r.mu.Unlock()
    if job==nil||!job.Attached(attachment){return execution.ToolResult{},errClientTool}
    s.mu.Lock();client:=s.toolClients[attachment];s.mu.Unlock();if client==nil{return execution.ToolResult{},errClientTool}
    return client.callBound(ctx,job,nil,sid,request)
}

// Cancellation belongs to this authenticated connection's RPC turn only. It
// cannot stop a PTY or a replacement connection's work by guessing a session.
func(c *clientCalls)cancelTurn(sid string)error{
    if _,err:=c.authority().authorize(c.auth,identity.NativeAccess);err!=nil{return err};c.mu.Lock();turn:=c.turn;c.mu.Unlock()
    if turn==nil||turn.sid!=sid{return errClientTool};turn.cancel()
    select{case <-turn.done:return nil;case <-time.After(8*time.Second):return errBusy;case <-c.auth.Context().Done():return errClientTool}
}
