package task

import (
    "agenux-cli/internal/store"
    "bytes"
    "context"
    "crypto/hmac"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "io"
    "net"
    "net/http"
    "strconv"
    "time"
)
type pushEvent struct{Seq uint64;Event map[string]any}
func nextPushEvent(t Task,after uint64)(pushEvent,bool){
    for _,e:=range statusEvents(t){
        if e.Seq*2+1<=after{continue}
        if e.State=="completed"&&t.State=="completed"&&e.Seq*2>after{return pushEvent{e.Seq*2,map[string]any{"artifactUpdate":map[string]any{"taskId":t.ID,"contextId":taskContext(t),"artifact":a2aArtifact(t),"lastChunk":true}}},true}
        return pushEvent{e.Seq*2+1,map[string]any{"statusUpdate":map[string]any{"taskId":t.ID,"contextId":taskContext(t),"status":map[string]string{"state":"TASK_STATE_"+wireStates[e.State],"timestamp":wireTime(e.At)}}}},true
    };return pushEvent{},false
}
func livePush(d document,row PushRecord,now int64)bool{for _,g:=range d.Grants{if g.ID==row.GrantID{return !g.Revoked&&g.Expires>now}};return false}
// DeliverPush sends at most one event per subscription and 16 subscriptions per
// pass. The receiver deduplicates by stable event ID; retries are at-least-once.
// Revocation prevents new sends; bytes already sent cannot be recalled.
func (l *Ledger) DeliverPush(ctx context.Context)error{
    if ctx==nil{return ErrRequest};if !l.deliverMu.TryLock(){return nil};defer l.deliverMu.Unlock()
    rows:=[]PushRecord{}
    err:=l.state.Update(func(tx *store.Tx)error{d,err:=l.load(tx);if err!=nil{return err};for _,row:=range d.Push{if len(rows)==16{break};if row.Next>l.now().UnixMilli()||!livePush(d,row,l.now().UnixMilli())||l.endpoints[row.Config.URL]==""{continue};for _,t:=range d.Tasks{if t.ID==row.Config.TaskID{if _,ok:=nextPushEvent(t,row.Cursor);ok{rows=append(rows,row)};break}}};return nil});if err!=nil{return err}
    transport:=&http.Transport{Proxy:nil,DialContext:(&net.Dialer{Timeout:2*time.Second}).DialContext,TLSHandshakeTimeout:2*time.Second,ResponseHeaderTimeout:2*time.Second,MaxResponseHeaderBytes:65536,DisableCompression:true,MaxIdleConns:1}
    defer transport.CloseIdleConnections()
    client:=&http.Client{Transport:transport,Timeout:3*time.Second,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
    for _,row:=range rows{
        if err:=ctx.Err();err!=nil{return err};var event pushEvent;found:=false
        err=l.state.Update(func(tx *store.Tx)error{
            d,err:=l.load(tx);if err!=nil{return err};for _,current:=range d.Push{if current.Generation==row.Generation&&current.Cursor==row.Cursor&&livePush(d,current,l.now().UnixMilli()){
                for _,t:=range d.Tasks{if t.ID==row.Config.TaskID{event,found=nextPushEvent(t,row.Cursor);return nil}}
            }};return nil
        });if err!=nil{return err};if !found{continue}
        body,err:=json.Marshal(event.Event);if err!=nil||len(body)>1048576{return ErrLimit}
        request,err:=http.NewRequestWithContext(ctx,"POST",row.Config.URL,bytes.NewReader(body));if err!=nil{return ErrState}
        signature:=hmac.New(sha256.New,[]byte(l.endpoints[row.Config.URL]));signature.Write(body)
        request.Header.Set("Content-Type","application/json");request.Header.Set("X-Agenux-Event-ID",row.Config.TaskID+":"+strconv.FormatUint(event.Seq,10));request.Header.Set("X-Agenux-Signature",hex.EncodeToString(signature.Sum(nil)))
        if row.Config.Token!=""{request.Header.Set("X-A2A-Notification-Token",row.Config.Token)}
        response,sendErr:=client.Do(request);success:=false
        if response!=nil{success=sendErr==nil&&response.StatusCode>=200&&response.StatusCode<300;io.Copy(io.Discard,io.LimitReader(response.Body,4096));response.Body.Close()}
        err=l.change(func(d *document)error{for i:=range d.Push{current:=&d.Push[i];if current.Generation!=row.Generation||current.Cursor!=row.Cursor{continue}
            if success{current.Cursor=event.Seq;current.Retries=0;current.Next=0
            }else{shift:=current.Retries;if shift>7{shift=7};delay:=int64(500)<<shift;if delay>60000{delay=60000};if current.Retries<8{current.Retries++};current.Next=l.now().UnixMilli()+delay};break
        };return nil});if err!=nil{return err}
    };return nil
}
func (l *Ledger) RunPush(ctx context.Context)error{
    if ctx==nil{return ErrRequest};ticker:=time.NewTicker(500*time.Millisecond);defer ticker.Stop()
    for{select{case <-ctx.Done():return nil;case <-ticker.C:if err:=l.DeliverPush(ctx);err!=nil{if ctx.Err()!=nil{return nil};return err}}}
}
