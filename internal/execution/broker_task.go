//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/task"
    "bytes"
    "context"
    "encoding/binary"
    "encoding/json"
    "io"
    "net"
    "time"
    "unicode/utf8"
)
func writeTaskFrame(conn *net.UnixConn,value any)error{
    data,err:=json.Marshal(value);if err!=nil||len(data)>524288{return ErrIsolation}
    if binary.Write(conn,binary.BigEndian,uint32(len(data)))!=nil{return ErrIsolation}
    for len(data)>0{n,err:=conn.Write(data);if err!=nil||n==0{return ErrIsolation};data=data[n:]};return nil
}
func serveTask(conn *net.UnixConn,policy *IsolatedPolicy,request BrokerRequest,release func())error{
    ctx,cancel:=context.WithTimeout(context.Background(),610*time.Second);defer cancel();conn.SetReadDeadline(time.Time{})
    done:=make(chan struct{});go func(){defer close(done);var command [1]byte;conn.Read(command[:]);cancel()}()
    defer func(){conn.Close();<-done}()
    result:=policy.runTask(ctx,request);release()
    // The reply is sent only after Run has waited/reaped the exact child. A
    // controller cancellation does not release its worker slot before this ack.
    conn.SetWriteDeadline(time.Now().Add(5*time.Second));return writeTaskFrame(conn,result)
}
func isolatedTask(ctx context.Context,socket,principal string,request *FixedTaskRequest)(fixedTaskReply,error){
    if ctx==nil||!identity.ValidPrincipalID(principal)||!validFixedRequest(request){return fixedTaskReply{},ErrIsolation}
    conn,err:=connectBroker(ctx,socket);if err!=nil{return fixedTaskReply{},err};defer conn.Close()
    conn.SetDeadline(time.Now().Add(10*time.Second))
    if err=writeTaskFrame(conn,BrokerRequest{Version:1,Operation:"task",Principal:principal,Session:request.TaskID,Task:request});err!=nil{return fixedTaskReply{},err}
    conn.SetDeadline(time.Now().Add(620*time.Second))
    done:=make(chan struct{});defer close(done)
    go func(){select{case <-ctx.Done():conn.SetWriteDeadline(time.Now().Add(time.Second));conn.Write([]byte{'C'});conn.SetReadDeadline(time.Now().Add(5*time.Second));case <-done:}}()
    var length uint32;if binary.Read(conn,binary.BigEndian,&length)!=nil||length==0||length>524288{return fixedTaskReply{},ErrIsolation}
    data:=make([]byte,length);if _,err=io.ReadFull(conn,data);err!=nil{return fixedTaskReply{},ErrIsolation}
    var reply fixedTaskReply;decoder:=json.NewDecoder(bytes.NewReader(data));decoder.DisallowUnknownFields()
    if decoder.Decode(&reply)!=nil||decoder.Decode(new(any))!=io.EOF||len(reply.Model)>256||!utf8.ValidString(reply.Model)||!validTaskUsage(reply.Usage)||task.ValidateResult(reply.Artifact,reply.Parts,reply.ReplyMode)!=nil{return fixedTaskReply{},ErrIsolation}
    if reply.Failure!=""&&!knownProviderFailure(reply.Failure){return fixedTaskReply{},ErrIsolation}
    if reply.SideEffect!=""&&reply.SideEffect!="none"&&reply.SideEffect!="unknown"{return fixedTaskReply{},ErrIsolation}
    if ctx.Err()!=nil{return fixedTaskReply{},ctx.Err()}
    switch reply.Status{case "completed","failed","canceled","rejected":return reply,nil};return fixedTaskReply{},ErrIsolation
}
// IsolatedTaskExecutor pins the endpoint and profile at deployment time. The
// request carries only the authenticated principal and bounded attempt input.
func IsolatedTaskExecutor(socket,profile string)task.Executor{
    return func(ctx context.Context,in task.Input)(task.Outcome,error){
        request:=&FixedTaskRequest{Profile:profile,TaskID:in.TaskID,AttemptID:in.AttemptID,Text:in.Text,MessageID:in.MessageID,Dispatch:in.Dispatch,Attachments:in.Attachments}
        reply,err:=isolatedTask(ctx,socket,in.Principal,request)
        if err!=nil{return task.Outcome{Failure:"UNKNOWN",SideEffect:"unknown"},err}
        if len(reply.Usage)>0&&string(reply.Usage)!="null"&&in.ObserveUsage!=nil{if err=in.ObserveUsage(reply.Usage);err!=nil{return task.Outcome{Failure:"UNKNOWN",SideEffect:"unknown"},err}}
        if reply.Status!="completed"{effect:="unknown";if reply.Status=="rejected"||reply.SideEffect=="none"{effect="none"};code:=reply.Failure;if code==""{code="UNKNOWN"};return task.Outcome{Failure:code,SideEffect:effect,Model:reply.Model},ErrIsolation}
        return task.Outcome{Artifact:reply.Artifact,Parts:reply.Parts,ReplyMode:reply.ReplyMode,SideEffect:"none",Model:reply.Model},nil
    }
}
