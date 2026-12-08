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
func TestReverseToolReplyAndDetachFence(t *testing.T){
    s,owner:=fixture(t)
    s.terminals=&terminalRegistry{jobs:map[string]*execution.Managed{},launch:func(ctx context.Context,p identity.Principal,sid string,cols,rows int,catalog string)(*execution.Managed,error){
        command:=exec.Command("/bin/cat");command.Dir=t.TempDir();command.Env=[]string{}
        child,err:=execution.StartLocalPTY(command,cols,rows);if err!=nil{return nil,err};return execution.Manage(child,catalog)
    }}
    peer,_:=connect(t,s,context.Background());c:=rpc(peer);authenticated(t,c,time.Now())
    opened:=c.call(t,"session.open",map[string]any{});var session struct{SessionID string};json.Unmarshal(opened["result"],&session)
    result:=c.call(t,"terminal.open",map[string]any{"sessionId":session.SessionID,"mode":"control","cols":80,"rows":24})
    var attachment struct{AttachmentID string};if json.Unmarshal(result["result"],&attachment)!=nil||attachment.AttachmentID==""{t.Fatal("attach failed")}
    request:=execution.ToolRequest{Name:"fixed",Arguments:map[string]any{}}
    call:=func()<-chan error{done:=make(chan error,1);go func(){reply,err:=s.dispatchTool(context.Background(),owner,session.SessionID,attachment.AttachmentID,request);if err==nil&&len(reply.Content)!=1{err=errClientTool};done<-err}();return done}
    readRequest:=func()map[string]json.RawMessage{for{packet,err:=c.reader.Read();if err!=nil{t.Fatal(err)};var method string;json.Unmarshal(packet["method"],&method);if method=="clientTool.call"{return packet}}}
    done:=call();packet:=readRequest();response,_:=json.Marshal(map[string]any{"jsonrpc":"2.0","id":packet["id"],"result":map[string]any{"content":[]any{map[string]string{"type":"text","text":"synthetic"}}}})
    if _,err:=peer.Write(append(response,'\n'));err!=nil{t.Fatal(err)}
    select{case err:=<-done:if err!=nil{t.Fatal(err)};case <-time.After(5*time.Second):t.Fatal("reverse response stalled")}
    done=call();late:=readRequest()
    c.call(t,"terminal.detach",map[string]any{"sessionId":session.SessionID,"attachmentId":attachment.AttachmentID})
    select{case err:=<-done:if err!=errClientTool{t.Fatal("detach did not cancel tool",err)};case <-time.After(5*time.Second):t.Fatal("detach stalled")}
    // A valid late reply is discarded, not assigned to a later call/run.
    response,_=json.Marshal(map[string]any{"jsonrpc":"2.0","id":late["id"],"result":map[string]any{"content":[]any{}}});peer.Write(append(response,'\n'))
    status:=c.call(t,"agent.status",map[string]any{});if len(status["error"])>0{t.Fatal("late reply broke connection")}
    if _,err:=s.dispatchTool(context.Background(),owner,session.SessionID,attachment.AttachmentID,request);err!=errClientTool{t.Fatal("detached controller invoked",err)}
}
