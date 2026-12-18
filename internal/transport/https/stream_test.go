package consumerhttp

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/core"
    "bufio"
    "context"
    "encoding/json"
    "net/http"
    "net/http/httptest"
    "os"
    "sync/atomic"
    "testing"
    "time"
)

func TestStreamRapidCompletion(t *testing.T){testLiveStream(t,false)}
func TestStreamApplicationSuspended(t *testing.T){testLiveStream(t,true)}

func testLiveStream(t *testing.T,suspend bool){
    t.Helper()
    var suspended atomic.Bool
    c:=claims{Tools:grantedTools{},Active:true,Iss:"https://issuer.test",Aud:"instance",Sub:"subject",Client:"app",App:"app",Tenant:"t",Grant:"g",TokenType:"DPoP",Scope:"session:create session:read chat:send",Exp:time.Now().Unix()+120}
    c.Cnf.JKT="key"
    issuer:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        if suspended.Load(){json.NewEncoder(w).Encode(claims{Tools:grantedTools{}});return}
        json.NewEncoder(w).Encode(c)
    }))
    defer issuer.Close()
    instance,err:=core.ResolveInstance(identity.Consumer,c.Aud,"pi");if err!=nil{t.Fatal(err)}
    v:=&verifier{instance:instance,cfg:Config{Issuer:c.Iss,Audience:c.Aud,Applications:map[string]Application{"app":{"t","app"}}},client:*issuer.Client(),endpoint:issuer.URL}
    ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second)
    defer cancel()
    a,err:=v.inspect(ctx,"opaque","session:read")
    if err!=nil{t.Fatal(err)}
    root:=t.TempDir()
    if err=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
    svc,err:=core.OpenTextService(c.Aud,root,&testCLIBroker{root:root,audience:c.Aud},core.Limits{})
    if err!=nil{t.Fatal(err)}
    defer svc.Close()
    g:=gateway{auth:v,service:svc}
    id,err:=svc.Create(a.sessions);if err!=nil{t.Fatal(err)}
    submit:=func(){
        if _,err:=svc.Submit(a.sessions,id,"one","first",func(context.Context)bool{return true});err!=nil{t.Fatal(err)}
    }
    server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        r.SetPathValue("id",id)
        g.stream(w,r,a)
    }))
    defer server.Close()
    req,_:=http.NewRequestWithContext(ctx,"GET",server.URL,nil)
    resp,err:=server.Client().Do(req)
    if err!=nil{t.Fatal(err)}
    defer resp.Body.Close()
    scan:=bufio.NewScanner(resp.Body)
    if !scan.Scan() || scan.Text()!=": live"{t.Fatal("missing heartbeat")}
    if suspend{
        suspended.Store(true)
        submit()
        for scan.Scan(){
            if scan.Text()!=""{t.Fatal("event after application suspension")}
        }
        if err=scan.Err();err!=nil||ctx.Err()!=nil{t.Fatal("stream did not close on authorization recheck",err)}
        return
    }
    submit()
    for scan.Scan(){if scan.Text()=="event: done"{return}}
    t.Fatal("terminal event missing")
}
