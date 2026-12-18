package consumerhttp

import (
    "agenux-cli/internal/core"
    "bufio"
    "context"
    "encoding/json"
    "net/http"
    "net/http/httptest"
    "os"
    "strconv"
    "strings"
    "sync/atomic"
    "testing"
    "time"
)

// Repeat the Console burst against actual stream observers. The isolated
// issuer models a single global cursor and never releases test credentials.
func TestBuilderRevocationWave(t *testing.T){
    if os.Getenv("AGENUX_TEST_WAVE")!="1"{t.Skip("explicit TLS load")}
    const total,victims=112,80
    root:=t.TempDir()
    if err:=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
    svc,err:=core.OpenTextService("resource",root,&streamBroker{},core.Limits{HTTPSSlotMode:core.SlotMultiplexed})
    if err!=nil{t.Fatal(err)}
    defer svc.Close()
    expiry:=time.Now().Unix()+150
    var cutoff,checks,events atomic.Int64
    issuer:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        if r.URL.Path=="/internal/v1/authorization-events"{
            last,_:=strconv.Atoi(r.FormValue("cursor"))
            for range 10{
                if int(cutoff.Load())+1!=last{break}
                select{case <-time.After(60*time.Millisecond):case <-r.Context().Done():return}
            }
            cur:=int(cutoff.Load())+1
            if cur!=last{events.Add(1)}
            json.NewEncoder(w).Encode(map[string]any{"epoch":"one","cursor":cur,"reset":last==0||cur>last+1})
            return
        }
        checks.Add(1)
        token:=r.FormValue("token")
        n,_:=strconv.Atoi(strings.TrimPrefix(token,"owner"))
        c:=claims{Tools:grantedTools{},Active:int64(n)>=cutoff.Load(),Iss:"https://issuer.test",Aud:"resource",Sub:token,Client:"guard",App:"app",Tenant:"t",Grant:token,TokenType:"DPoP",Scope:"session:create session:read chat:send",Exp:expiry}
        c.Cnf.JKT=token
        json.NewEncoder(w).Encode(c)
    }))
    defer issuer.Close()
    v:=&verifier{instance:svc.Instance(),client:*issuer.Client(),endpoint:issuer.URL,authorizeEndpoint:issuer.URL+"/internal/v1/authorize",feed:&authorizationFeed{},
        cfg:Config{Audience:"resource",Issuer:"https://issuer.test",Applications:map[string]Application{"guard":{"t","app"}}}}
    defer v.client.CloseIdleConnections()
    v.client.Transport.(*http.Transport).MaxIdleConnsPerHost=16
    svc.ObserveAuthorization(v.observe)
    ctx,cancel:=context.WithTimeout(context.Background(),25*time.Second)
    defer cancel()
    g:=gateway{auth:v,service:svc}
    var users [total]authorization
    var ids [total]string
    for i:=range total{
        users[i],err=v.inspect(ctx,"owner"+strconv.Itoa(i),"session:read");if err!=nil{t.Fatal(err)}
        ids[i],err=svc.Create(users[i].sessions);if err!=nil{t.Fatal(err)}
    }
    server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        i,e:=strconv.Atoi(r.URL.Path[1:])
        if e!=nil||i<0||i>=total{w.WriteHeader(404);return}
        r.SetPathValue("id",ids[i])
        g.stream(w,r,users[i])
    }))
    defer server.Close()
    defer cancel()
    ready:=make(chan bool,total)
    type outcome struct{index int;closed,done bool}
    results:=make(chan outcome,total)
    for i:=range total{
        go func(){
            req,_:=http.NewRequestWithContext(ctx,"GET",server.URL+"/"+strconv.Itoa(i),nil)
            resp,err:=server.Client().Do(req)
            if err!=nil{ready<-false;return}
            defer resp.Body.Close()
            s:=bufio.NewScanner(resp.Body)
            if !s.Scan()||s.Text()!=": live"{ready<-false;return}
            ready<-true
            seen:=false
            for s.Scan(){
                line:=s.Text()
                if strings.HasPrefix(line,"data: "){
                    var event core.TextEvent
                    if json.Unmarshal([]byte(line[6:]),&event)!=nil||event.Text!=users[i].token{results<-outcome{index:i};return}
                    seen=true
                }
                if line=="event: done"{results<-outcome{index:i,done:seen};return}
            }
            results<-outcome{index:i,closed:!seen&&s.Err()==nil&&ctx.Err()==nil}
        }()
    }
    for range total{if !<-ready{t.Fatal("not ready")}}
    time.Sleep(1200*time.Millisecond)
    before:=checks.Load()
    for n:=8;n<=victims;n+=8{cutoff.Store(int64(n));time.Sleep(100*time.Millisecond)}
    start:=time.Now()
    for range victims{
        select{
        case o:=<-results:if !o.closed||o.index>=victims{t.Fatal("incorrect stream shutdown",o)}
        case <-time.After(3*time.Second):t.Fatal("revoked stream remained open")
        }
    }
    t.Log("streams terminated",victims,"checks",checks.Load()-before,"versions",events.Load(),"additional drain",time.Since(start))
    for i:=victims;i<total;i++{
        a:=users[i]
        if _,err=svc.Submit(a.sessions,ids[i],"next",a.token,func(ctx context.Context)bool{return v.current(ctx,a)});err!=nil{t.Fatal(err)}
    }
    for i:=victims;i<total;i++{
        select{
        case o:=<-results:if !o.done||o.index<victims{t.Fatal("control user failure",o)}
        case <-ctx.Done():t.Fatal("controls timed out")
        }
    }
}
