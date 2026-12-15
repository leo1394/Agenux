package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/transport/a2x"
    "bytes"
    "context"
    "encoding/base64"
    "encoding/json"
    "os"
    "strings"
    "testing"
    "time"
)

func TestTerminalNotificationBurstBehindHistory(t *testing.T){
    s,_:=terminalFixture(t)
    s.nativeTurn=func(context.Context,identity.Principal,string,execution.PiTurnRequest,func(context.Context,execution.ToolRequest)(execution.ToolResult,error),func(string,string)error)(execution.PiTurnResult,error){
        return execution.PiTurnResult{},execution.ErrPiTurn
    }
    entered,release:=make(chan struct{}),make(chan struct{})
    s.nativeHistory=func(ctx context.Context,_ identity.Principal,_ string,_ *int)(adapter.HistoryPage,error){
        close(entered)
        select{case <-release:case <-ctx.Done():}
        return adapter.HistoryPage{Messages:[]adapter.HistoryMessage{}},nil
    }
    peer,_:=connect(t,s,context.Background());c:=rpc(peer);authenticated(t,c,time.Now())
    var opened struct{SessionID string}
    if err:=json.Unmarshal(c.call(t,"session.open",map[string]any{})["result"],&opened);err!=nil{t.Fatal(err)}
    var attached struct{AttachmentID string;Epoch uint64}
    params:=map[string]any{"sessionId":opened.SessionID,"mode":"control","cols":80,"rows":24}
    if err:=json.Unmarshal(c.call(t,"terminal.open",params)["result"],&attached);err!=nil{t.Fatal(err)}
    send:=func(method string,p any,id int){
        t.Helper()
        msg:=map[string]any{"jsonrpc":"2.0","method":method,"params":p}
        if id!=0{msg["id"]=id}
        if err:=json.NewEncoder(peer).Encode(msg);err!=nil{t.Fatal(method,err)}
    }
    send("session.history",map[string]string{"sessionId":opened.SessionID},50)
    select{case <-entered:case <-time.After(2*time.Second):t.Fatal("history did not start")}
    p:=map[string]any{"sessionId":opened.SessionID,"attachmentId":attached.AttachmentID,"epoch":attached.Epoch}
    want:=strings.Repeat("abcdefg",12)
    for i,ch:=range []byte(want){
        p["cols"]=80+i;p["rows"]=24
        send("terminal.resize",p,0)
        p["data"]=base64.StdEncoding.EncodeToString([]byte{ch})
        send("terminal.input",p,0)
    }
    // A cancellation for a nonexistent turn is a reader-side barrier.
    send("task.cancel",map[string]string{"sessionId":opened.SessionID},51)
    for{frame,err:=c.reader.Read();if err!=nil{t.Fatal(err)};if string(frame["id"])=="51"{break}}
    close(release)
    send("terminal.input",map[string]any{"sessionId":opened.SessionID,"attachmentId":attached.AttachmentID,"epoch":attached.Epoch,"data":"Cg=="},52)
    var output bytes.Buffer
    history,ack:=false,false
    peer.SetReadDeadline(time.Now().Add(8*time.Second))
    for !history||!ack||!strings.Contains(output.String(),want){
        frame,err:=c.reader.Read();if err!=nil{t.Fatal("burst disconnected or reordered",err)}
        switch string(frame["id"]){
        case "50":history=frame["result"]!=nil
        case "52":ack=string(frame["result"])=="{}"
        }
        if string(frame["method"])=="\"terminal.data\""{
            var data struct{Data []byte}
            if err=json.Unmarshal(frame["params"],&data);err!=nil{t.Fatal(err)}
            output.Write(data.Data)
        }
    }
    if c.call(t,"agent.info",map[string]any{})["result"]==nil{t.Fatal("connection lost")}
}

func TestLongHistoryFitsA2XFrames(t *testing.T){
    s,p:=fixture(t)
    sid,err:=s.sessions.Open(p);if err!=nil{t.Fatal(err)}
    body:=strings.Repeat("<",105000)
    s.nativeHistory=func(_ context.Context,_ identity.Principal,_ string,before *int)(adapter.HistoryPage,error){
        rows:=[]adapter.HistoryMessage{{ID:"first",Text:body},{ID:"last",Text:body}}
        if before!=nil{rows=rows[:*before]}
        return adapter.HistoryPage{Messages:rows},nil
    }
    peer,_:=connect(t,s,context.Background());c:=rpc(peer);authenticated(t,c,time.Now())
    params:=map[string]any{"sessionId":sid}
    for i,want:=range []string{"last","first"}{
        var page adapter.HistoryPage
        if err=json.Unmarshal(c.call(t,"session.history",params)["result"],&page);err!=nil{t.Fatal(err)}
        if len(page.Messages)!=1||page.Messages[0].ID!=want||page.Messages[0].Text!=body{t.Fatal("wrong page")}
        if i==0{
            if page.Next==nil||*page.Next!=1{t.Fatal("wrong cursor")}
            params["before"]=*page.Next
        }else if page.Next!=nil{t.Fatal("cursor did not terminate")}
    }
}


func TestTerminalWheelBurst(t *testing.T){
    s,_:=terminalFixture(t)
    peer,_:=connect(t,s,context.Background());c:=rpc(peer);authenticated(t,c,time.Now())
    var opened struct{SessionID string}
    if err:=json.Unmarshal(c.call(t,"session.open",map[string]any{})["result"],&opened);err!=nil{t.Fatal(err)}
    var attached struct{AttachmentID string;Epoch uint64}
    params:=map[string]any{"sessionId":opened.SessionID,"mode":"control","cols":80,"rows":24}
    if err:=json.Unmarshal(c.call(t,"terminal.open",params)["result"],&attached);err!=nil{t.Fatal(err)}
    p:=map[string]any{"sessionId":opened.SessionID,"attachmentId":attached.AttachmentID,"epoch":attached.Epoch,"data":base64.StdEncoding.EncodeToString([]byte("\x1b[<64;20;10M"))}
    frame,_:=json.Marshal(map[string]any{"jsonrpc":"2.0","method":"terminal.input","params":p})
    frame=append(frame,'\n')
    peer.SetDeadline(time.Now().Add(8*time.Second))
    // Janus continuously drains the output stream while forwarding SGR input.
    // A test client that does not read would exercise slow-reader eviction.
    sent:=make(chan error,1)
    go func(){
        for i:=0;i<320;i++{
            if _,err:=peer.Write(frame);err!=nil{sent<-err;return}
            time.Sleep(400*time.Microsecond)
            if i%16==15{time.Sleep(16*time.Millisecond)}
        }
        p["data"]="Cg=="
        sent<-json.NewEncoder(peer).Encode(map[string]any{"jsonrpc":"2.0","id":55,"method":"terminal.input","params":p})
    }()
    for{
        response,err:=c.reader.Read();if err!=nil{t.Fatal("wheel burst disconnected",err)}
        if len(response["method"])>0{continue}
        if string(response["id"])!="55"||string(response["result"])!="{}"{t.Fatal("lost attachment",string(response["error"]))}
        break
    }
    if err:=<-sent;err!=nil{t.Fatal(err)}
    if c.call(t,"agent.info",map[string]any{})["result"]==nil{t.Fatal("lost connection")}
}

func TestOversizedHistoryReturnsErrorWithoutDisconnect(t *testing.T){
    s,p:=fixture(t)
    sid,err:=s.sessions.Open(p);if err!=nil{t.Fatal(err)}
    s.nativeHistory=func(context.Context,identity.Principal,string,*int)(adapter.HistoryPage,error){
        return adapter.HistoryPage{Messages:[]adapter.HistoryMessage{{Text:strings.Repeat("x",a2x.MaxFrameBytes)}}},nil
    }
    peer,_:=connect(t,s,context.Background());c:=rpc(peer);authenticated(t,c,time.Now())
    if got:=errorMessage(t,c.call(t,"session.history",map[string]string{"sessionId":sid}));got!=errHistorySize.Error(){t.Fatal(got)}
    if c.call(t,"agent.info",map[string]any{})["result"]==nil{t.Fatal("lost connection")}
}

func TestSaturatedTurnRoutesReverseReplyAndCancel(t *testing.T){
    s,_:=terminalFixture(t)
    replied:=make(chan bool,1)
    s.nativeTurn=func(ctx context.Context,_ identity.Principal,_ string,_ execution.PiTurnRequest,tool func(context.Context,execution.ToolRequest)(execution.ToolResult,error),_ func(string,string)error)(execution.PiTurnResult,error){
        _,err:=tool(ctx,execution.ToolRequest{Name:"fixed",Arguments:map[string]any{}})
        replied<-err==nil
        <-ctx.Done()
        return execution.PiTurnResult{},execution.ErrPiTurn
    }
    peer,_:=connect(t,s,context.Background());c:=rpc(peer);authenticated(t,c,time.Now())
    var opened struct{SessionID string}
    if err:=json.Unmarshal(c.call(t,"session.open",map[string]any{})["result"],&opened);err!=nil{t.Fatal(err)}
    send:=func(m map[string]any){
        t.Helper();m["jsonrpc"]="2.0"
        if err:=json.NewEncoder(peer).Encode(m);err!=nil{t.Fatal(err)}
    }
    peer.SetDeadline(time.Now().Add(5*time.Second))
    send(map[string]any{"method":"task.send","id":40,"params":map[string]string{"sessionId":opened.SessionID,"text":"test"}})
    tool,err:=c.reader.Read();if err!=nil||string(tool["method"])!="\"clientTool.call\""{t.Fatal("tool call",err)}
    for i:=0;i<a2x.RequestWindow+16;i++{
        send(map[string]any{"method":"terminal.input","params":map[string]string{"sessionId":opened.SessionID,"data":"eA=="}})
    }
    send(map[string]any{"method":"agent.info","id":42})
    busy,err:=c.reader.Read();if err!=nil||string(busy["id"])!="42"||errorMessage(t,busy)!=errBusy.Error(){t.Fatal("missing overload response",err)}
    send(map[string]any{"id":tool["id"],"result":map[string]any{"content":[]any{}}})
    select{case ok:=<-replied:if !ok{t.Fatal("tool rejected")};case <-time.After(2*time.Second):t.Fatal("tool stalled")}
    send(map[string]any{"method":"task.cancel","id":41,"params":map[string]string{"sessionId":opened.SessionID}})
    for i:=0;i<2;i++{
        packet,err:=c.reader.Read();if err!=nil{t.Fatal("lost cancellation",err)}
        if string(packet["id"])=="41"&&string(packet["result"])=="{}"{return}
    }
    t.Fatal("missing cancellation response")
}

func TestHistoryFramePreservesAbsoluteCursor(t *testing.T){
    base:=17
    row:=adapter.HistoryMessage{Text:strings.Repeat("界",180000)}
    page,err:=fitHistoryPage(adapter.HistoryPage{Messages:[]adapter.HistoryMessage{row,row,row},Next:&base},json.RawMessage(`"history-id"`))
    if err!=nil||len(page.Messages)!=1||page.Next==nil||*page.Next!=19{t.Fatal("cursor lost",err)}
}

func TestRevokeWhileNotificationQueueFull(t *testing.T){
    s,p:=fixture(t)
    entered:=make(chan struct{})
    s.nativeHistory=func(ctx context.Context,_ identity.Principal,_ string,_ *int)(adapter.HistoryPage,error){
        close(entered);<-ctx.Done()
        return adapter.HistoryPage{},ctx.Err()
    }
    sid,err:=s.sessions.Open(p);if err!=nil{t.Fatal(err)}
    peer,done:=connect(t,s,context.Background());c:=rpc(peer);authenticated(t,c,time.Now())
    if err=json.NewEncoder(peer).Encode(map[string]any{"jsonrpc":"2.0","method":"session.history","id":40,"params":map[string]string{"sessionId":sid}});err!=nil{t.Fatal(err)}
    select{case <-entered:case <-time.After(2*time.Second):t.Fatal("history not entered")}
    notification:=[]byte("{\"jsonrpc\":\"2.0\",\"method\":\"terminal.resize\",\"params\":{}}\n")
    if _,err=peer.Write(bytes.Repeat(notification,a2x.RequestWindow));err!=nil{t.Fatal(err)}
    if err=json.NewEncoder(peer).Encode(map[string]any{"jsonrpc":"2.0","id":41,"method":"agent.info"});err!=nil{t.Fatal(err)}
    full,err:=c.reader.Read();if err!=nil||string(full["id"])!="41"||errorMessage(t,full)!=errBusy.Error(){t.Fatal("expected saturation",err)}
    if _,err=peer.Write(notification);err!=nil{t.Fatal(err)}
    if err=os.WriteFile(s.mapping,[]byte(`{"principals":[]}`),0600);err!=nil{t.Fatal(err)}
    select{case <-done:case <-time.After(2*time.Second):t.Fatal("revocation did not interrupt queue wait")}
}
