package task

import (
    "context"
    "crypto/hmac"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "io"
    "net/http"
    "net/http/httptest"
    "strings"
    "sync"
    "sync/atomic"
    "testing"
    "time"
)
func pushLedger(t *testing.T,endpoint string)*Ledger{t.Helper();base,_:=testLedger(t);l,err:=NewConfigured(base.state,base.instance,[]Profile{{Name:"report"}},map[string]string{endpoint:strings.Repeat("k",32)});if err!=nil{t.Fatal(err)};return l}
func addPush(t *testing.T,l *Ledger,g Issued,id string){t.Helper();endpoint:="";for url:=range l.endpoints{endpoint=url};_,err:=l.A2A(context.Background(),owner,g.GrantID,g.Credential,"CreateTaskPushNotificationConfig",params(map[string]any{"taskId":id,"id":"sink","url":endpoint,"token":"synthetic-token"}));if err!=nil{t.Fatal(err)}}
func TestPushConfigurationScopeAndAtomicSubmission(t *testing.T){
    l:=pushLedger(t,"https://example.invalid/hook");g:=issue(t,l);other:=issue(t,l);v:=submit(t,l,g,"one");addPush(t,l,g,v.ID)
    if _,err:=l.A2A(context.Background(),owner,other.GrantID,other.Credential,"GetTaskPushNotificationConfig",params(map[string]any{"taskId":v.ID,"id":"sink"}));err!=ErrA2ANotFound{t.Fatal("cross-grant config visible",err)}
    request:=params(map[string]any{"message":map[string]any{"messageId":"bad","role":"ROLE_USER","parts":[]any{map[string]string{"text":"no orphan"}}},"configuration":map[string]any{"returnImmediately":true,"taskPushNotificationConfig":map[string]string{"url":"http://127.0.0.1:1/unregistered"}}})
    if _,err:=l.A2A(context.Background(),owner,g.GrantID,g.Credential,"SendMessage",request);err!=ErrA2AInput{t.Fatal(err)}
    rows,err:=l.List(owner);if err!=nil||len(rows)!=1{t.Fatal("invalid config left task",err)}
    for _,url:=range []string{"http://example.invalid/hook","https://user:password@example.invalid/hook","file:///tmp/out","https://example.invalid/#fragment"}{if validPushURL(url){t.Fatal("unsafe endpoint")}}
    if _,err=l.A2A(context.Background(),owner,g.GrantID,g.Credential,"DeleteTaskPushNotificationConfig",params(map[string]string{"taskId":v.ID,"id":"sink"}));err!=nil{t.Fatal(err)}
}
func TestPushSignatureBackoffCursorAndRevocation(t *testing.T){
    var mu sync.Mutex;ids:=[]string{};valid:=true
    server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){body,_:=io.ReadAll(r.Body);mac:=hmac.New(sha256.New,[]byte(strings.Repeat("k",32)));mac.Write(body)
        mu.Lock();defer mu.Unlock();if r.Method!="POST"||r.Header.Get("X-Agenux-Signature")!=hex.EncodeToString(mac.Sum(nil))||r.Header.Get("X-A2A-Notification-Token")!="synthetic-token"{valid=false};ids=append(ids,r.Header.Get("X-Agenux-Event-ID"));if len(ids)==1{w.WriteHeader(503)}else{w.WriteHeader(204)}
    }));defer server.Close()
    l:=pushLedger(t,server.URL);now:=time.Now();l.now=func()time.Time{return now};g:=issue(t,l);v:=submit(t,l,g,"one");addPush(t,l,g,v.ID);active,err:=l.Claim();if err!=nil{t.Fatal(err)}
    ctx:=context.Background();for i:=0;i<2;i++{if err=l.DeliverPush(ctx);err!=nil{t.Fatal(err)}}
    mu.Lock();count:=len(ids);mu.Unlock();if count!=1{t.Fatal("backoff ignored")}
    now=now.Add(time.Second);if err=l.DeliverPush(ctx);err!=nil{t.Fatal(err)}
    if err=l.Finish(v.ID,active.AttemptID,"fixed result","","none");err!=nil{t.Fatal(err)}
    for i:=0;i<3;i++{if err=l.DeliverPush(ctx);err!=nil{t.Fatal(err)}}
    mu.Lock();ok:=valid&&len(ids)==4&&ids[0]==ids[1]&&ids[2]!=ids[3];mu.Unlock();if !ok{t.Fatal("signature/cursor/idempotence mismatch")}
    waiting:=submit(t,l,g,"two");addPush(t,l,g,waiting.ID);if _,err=l.Claim();err!=nil{t.Fatal(err)};if err=l.Revoke(owner,g.GrantID);err!=nil{t.Fatal(err)};if err=l.DeliverPush(ctx);err!=nil{t.Fatal(err)}
    mu.Lock();defer mu.Unlock();if len(ids)!=4{t.Fatal("revoked grant sent notification")}
}
func TestPushDoesNotFollowRedirect(t *testing.T){
    var redirected atomic.Int32;target:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){redirected.Add(1)}));defer target.Close()
    source:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){http.Redirect(w,r,target.URL,http.StatusTemporaryRedirect)}));defer source.Close()
    l:=pushLedger(t,source.URL);g:=issue(t,l);v:=submit(t,l,g,"one");addPush(t,l,g,v.ID);if _,err:=l.Claim();err!=nil{t.Fatal(err)};if err:=l.DeliverPush(context.Background());err!=nil{t.Fatal(err)};if redirected.Load()!=0{t.Fatal("redirect escaped configured endpoint")}
}
func TestPushSendConfigIsStoredWithTask(t *testing.T){
    l:=pushLedger(t,"https://example.invalid/hook");g:=issue(t,l)
    request:=params(map[string]any{"message":map[string]any{"messageId":"push","role":"ROLE_USER","parts":[]any{map[string]string{"text":"synthetic"}}},"configuration":map[string]any{"returnImmediately":true,"taskPushNotificationConfig":map[string]string{"url":"https://example.invalid/hook","id":"sink"}}})
    result,err:=l.A2A(context.Background(),owner,g.GrantID,g.Credential,"SendMessage",request);if err!=nil{t.Fatal(err)};id:=result.(map[string]any)["task"].(map[string]any)["id"].(string)
    result,err=l.A2A(context.Background(),owner,g.GrantID,g.Credential,"GetTaskPushNotificationConfig",params(map[string]string{"taskId":id,"id":"sink"}));if err!=nil{t.Fatal(err)};raw,_:=json.Marshal(result);if !strings.Contains(string(raw),id){t.Fatal("config not task-bound")}
}
