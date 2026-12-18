//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/terminal"
    "context"
    "io"
    "net"
    "net/http"
    "os"
    "strings"
    "testing"
    "time"
)
func channelClient(path string)*http.Client{
    return &http.Client{Timeout:3*time.Second,Transport:&http.Transport{DisableKeepAlives:true,DialContext:func(ctx context.Context,_,_ string)(net.Conn,error){return (&net.Dialer{}).DialContext(ctx,"unix",path)}}}
}
func postChannel(client *http.Client,path,token,body string)(int,error){
    r,_:=http.NewRequest("POST","http://run"+path,strings.NewReader(body));r.Header.Set("Authorization","Bearer "+token)
    response,err:=client.Do(r);if err!=nil{return 0,err};defer response.Body.Close();io.Copy(io.Discard,response.Body);return response.StatusCode,nil
}
func TestRunChannelRequiresUIDTokenAndLiveRun(t *testing.T){
    job,err:=Manage(helper(t),"[]");if err!=nil{t.Fatal(err)}
    ch,err:=NewRunChannel(socketTestRoot(),uint32(os.Getuid()),job,nil,nil);if err!=nil{t.Fatal(err)};defer ch.Close();client:=channelClient(ch.SocketPath())
    if status,err:=postChannel(client,"/ready","wrong","");err!=nil||status!=403{t.Fatal(status,err)}
    if status,err:=postChannel(client,"/ready",ch.Token(),"");err!=nil||status!=200{t.Fatal(status,err)}
    mode:="view";summary,_,err:=job.Attach("v","[]",terminal.OpenParams{Mode:&mode,Cols:80,Rows:24});if err!=nil||!summary.Ready{t.Fatal(summary,err)}
    other,err:=NewRunChannel(socketTestRoot(),uint32(os.Getuid()+1),job,nil,nil);if err!=nil{t.Fatal(err)};defer other.Close()
    if _,err=postChannel(channelClient(other.SocketPath()),"/ready",other.Token(),"");err==nil{t.Fatal("wrong kernel UID admitted")}
    ch.Close();if _,err=postChannel(client,"/ready",ch.Token(),"");err==nil{t.Fatal("closed token accepted")}
}
func TestRunChannelCapturesToolOwnerAndBlocksTakeover(t *testing.T){
    job,err:=Manage(helper(t),"[]");if err!=nil{t.Fatal(err)};control,view:="control","view"
    a,_,err:=job.Attach("a","[]",terminal.OpenParams{Mode:&control,Cols:80,Rows:24});if err!=nil{t.Fatal(err)}
    job.Attach("b","[]",terminal.OpenParams{Mode:&view,Cols:80,Rows:24})
    entered:=make(chan string,1);release:=make(chan struct{});defer close(release)
    ch,err:=NewRunChannel(socketTestRoot(),uint32(os.Getuid()),job,[]string{"fixture"},func(ctx context.Context,owner string,request ToolRequest)(ToolResult,error){entered<-owner;select{case <-ctx.Done():return ToolResult{},ctx.Err();case <-release:return ToolResult{Content:[]map[string]any{}},nil}});if err!=nil{t.Fatal(err)};defer ch.Close()
    done:=make(chan struct{});go func(){defer close(done);postChannel(channelClient(ch.SocketPath()),"/tool",ch.Token(),`{"name":"fixture","arguments":{}}`)}()
    select{case owner:=<-entered:if owner!="a"{t.Fatal(owner)};case <-time.After(3*time.Second):t.Fatal("tool not dispatched")}
    if _,err=job.Acquire("b",terminal.ControlParams{AttachmentID:"b",ExpectedEpoch:&a.Epoch,Takeover:true});err!=terminal.ErrInFlight{t.Fatal(err)}
    ch.Close();select{case <-done:case <-time.After(3*time.Second):t.Fatal("tool cancellation hung")}
}
