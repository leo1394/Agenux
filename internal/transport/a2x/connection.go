package a2x

import (
    "bytes"
    "context"
    "encoding/json"
    "io"
    "net"
    "sync"
    "time"
)

// Control routes cancellation and reverse responses independently of ordered
// request dispatch. Authentication and application errors stay with Core.
type Control struct{
    LongTurns bool
    Close func()
    Response func(map[string]json.RawMessage)error
    Cancel func(json.RawMessage)string
    InTurn func()bool
    TurnStarted <-chan struct{}
    Busy string
    Capacity error
}
type Request struct{
    ID json.RawMessage
    Method string
    Params map[string]json.RawMessage
}
func Reply(id json.RawMessage,result any,message string)map[string]any{
    response:=map[string]any{"jsonrpc":"2.0","id":id}
    if message!=""{response["error"]=map[string]any{"code":-32000,"message":message}}else{response["result"]=result}
    return response
}

func Sender(peer *net.UnixConn)func(any)error{
    writer:=NewWriter(peer)
    var writeMu sync.Mutex
    send:=func(message any)error{writeMu.Lock();defer writeMu.Unlock();frame,err:=json.Marshal(message);if err!=nil{return err};if err=peer.SetWriteDeadline(time.Now().Add(5*time.Second));err!=nil{return err};err=writer.WriteFrame(frame);if err!=nil{peer.Close()};return err}
    return send
}

func Serve(ctx context.Context,peer *net.UnixConn,handshakeDeadline time.Time,calls *Control,send func(any)error,dispatch func(Request)(any,string))error{
    reader:=NewReader(peer)
    authenticated:=false
    var err error
    requests:=newRequestQueue();readDone:=make(chan struct{})
    var readErr error
    go func(){
        defer close(readDone);defer close(requests.items);defer calls.Close()
        for{
            packet,e:=reader.Read()
            if e!=nil{readErr=e;return}
            if calls.Cancel!=nil&&string(packet["method"])==`"task.cancel"`{
                message:=calls.Cancel(packet["params"])
                if id,ok:=packet["id"];ok{
                    if !validID(id){readErr=ErrInvalidFrame;return}
                    if send(Reply(id,map[string]any{},message))!=nil{return}
                }
                continue
            }
            if _,hasMethod:=packet["method"];!hasMethod{
                if calls.Response(packet)!=nil{readErr=ErrInvalidFrame;return}
                continue
            }
            r:=incoming{packet["id"],packet["method"],packet["params"]}
            if requests.try(r){continue}
            // Never park the sole reader behind a turn waiting for a tool
            // response or task.cancel. Reject excess calls before dispatch.
            if r.id!=nil{
                if !validID(r.id){readErr=ErrInvalidFrame;return}
                if send(map[string]any{"jsonrpc":"2.0","id":r.id,"error":map[string]any{"code":-32000,"message":calls.Busy}})!=nil{return}
                continue
            }
            if !requests.wait(ctx,r,calls){readErr=calls.Capacity;return}
        }
    }()
    defer func(){calls.Close();peer.Close();<-readDone}()
    for{
        deadline:=handshakeDeadline;if authenticated{deadline=time.Now().Add(5*time.Minute)}
        if err=peer.SetReadDeadline(deadline);err!=nil{return err}
        request,ok:=requests.pop()
        if !ok{if readErr==io.EOF{return nil};return readErr}
        if ctx.Err()!=nil{return nil}
        id,hasID:=request.id,request.id!=nil
        var method string
        if json.Unmarshal(request.method,&method)!=nil||method==""||hasID&&!validID(id){return ErrInvalidFrame}
        params:=map[string]json.RawMessage{}
        if raw:=request.params;len(raw)>0&&!bytes.Equal(raw,[]byte("null")){
            if json.Unmarshal(raw,&params)!=nil||params==nil{return ErrInvalidFrame}
        }
        if calls.LongTurns&&(method=="message/send"||method=="task.send"){peer.SetReadDeadline(time.Now().Add(11*time.Minute))}
        result,message:=dispatch(Request{id,method,params})
        if method=="auth.verify"&&message==""{authenticated=true}
        if !hasID{continue}
        if err=send(Reply(id,result,message));err!=nil{return err}
    }
}
func validID(raw json.RawMessage)bool{
    if bytes.Equal(raw,[]byte("null")){return true}
    var value string;if json.Unmarshal(raw,&value)==nil{return true}
    var number json.Number;return json.Unmarshal(raw,&number)==nil
}

// Outbound serializes responses, notifications and reverse calls on one peer.
type Outbound func(any)error
func(send Outbound)Notify(method string,params any)error{
    return send(map[string]any{"jsonrpc":"2.0","method":method,"params":params})
}
func(send Outbound)Call(id,method string,params any)error{
    return send(map[string]any{"jsonrpc":"2.0","id":id,"method":method,"params":params})
}
func ResultBudget(id json.RawMessage,empty any)(int,error){
    envelope,err:=json.Marshal(Reply(id,empty,""))
    // Reserve space for a wider next cursor (or null) and the final newline.
    return MaxFrameBytes-len(envelope)-8,err
}

func CancelSession(cancel func(string)error,invalid string,safe func(error)string)func(json.RawMessage)string{
    return func(raw json.RawMessage)string{
        var params map[string]json.RawMessage
        var sid string
        if json.Unmarshal(raw,&params)!=nil||len(params)!=1||json.Unmarshal(params["sessionId"],&sid)!=nil||sid==""{return invalid}
        if err:=cancel(sid);err!=nil{return safe(err)}
        return ""
    }
}
