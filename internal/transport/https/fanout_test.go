package consumerhttp

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/core"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/session"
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

type streamBroker struct{grantBroker}
func(b *streamBroker)Capacity()int{return 1}
func(b *streamBroker)BeginInput(session.TextHandle,string,[]attachment.File)(execution.TextInvocation,error){return b,nil}
func(b *streamBroker)Complete(ctx context.Context,row *session.TextSession,bind func(string,string)error,emit func(string)error)error{
    if err:=bind("codex",adapter.AstraBaseline);err!=nil{return err}
    return emit(row.Turns[0].Input)
}

// Real loopback TLS connections and event streams with synthetic identities.
// The issuer models introspection only. Request proof validation is tested separately.
func TestBuilderTLSStreams(t *testing.T){
    if os.Getenv("AGENUX_TEST_TLS_STREAMS")!="1"{t.Skip("explicit loopback load test")}
    count:=100
    if raw:=os.Getenv("AGENUX_TEST_STREAM_COUNT");raw!=""{
        n,err:=strconv.Atoi(raw)
        if err!=nil||n<1||n>2000{t.Fatal("stream count outside 1..2000")}
        count=n
    }
    root:=t.TempDir()
    if err:=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
    svc,err:=core.OpenTextService("resource",root,&streamBroker{},core.Limits{HTTPSSlotMode:core.SlotMultiplexed,Scheduler:&core.Schedule{MaxPending:count,MaxPendingBytes:128<<20,QueueSeconds:30}})
    if err!=nil{t.Fatal(err)}
    defer svc.Close()
    expiry:=time.Now().Unix()+180
    var introspections,polls atomic.Int64
    issuer:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        if r.URL.Path=="/internal/v1/authorization-events"{
            polls.Add(1)
            if r.FormValue("epoch")!=""{
                select{case <-time.After(600*time.Millisecond):case <-r.Context().Done():return}
            }
            w.Write([]byte(`{"epoch":"test","cursor":1,"reset":false}`))
            return
        }
        introspections.Add(1)
        c:=claims{Tools:grantedTools{},Active:true,Iss:"https://issuer.test",Aud:"resource",Sub:r.FormValue("token"),Client:"guard",App:"app",Tenant:"t",Grant:"g",TokenType:"DPoP",Scope:"session:create session:read chat:send",Exp:expiry}
        c.Cnf.JKT="device"
        json.NewEncoder(w).Encode(c)
    }))
    defer issuer.Close()
    v:=&verifier{instance:svc.Instance(),client:*issuer.Client(),endpoint:issuer.URL,
        cfg:Config{Audience:"resource",Issuer:"https://issuer.test",Applications:map[string]Application{"guard":{"t","app"}}}}
    g:=gateway{auth:v,service:svc}
    if os.Getenv("AGENUX_TEST_EVENTS")=="1"{
        v.authorizeEndpoint=issuer.URL+"/internal/v1/authorize"
        v.feed=&authorizationFeed{}
        svc.ObserveAuthorization(v.observe)
    }
    users:=map[string]authorization{}
    ctx,cancel:=context.WithTimeout(context.Background(),150*time.Second)
    defer cancel()
    for range count{
        a,err:=v.inspect(ctx,randomID(),"session:read");if err!=nil{t.Fatal(err)}
        sid,err:=svc.Create(a.sessions);if err!=nil{t.Fatal(err)}
        users[sid]=a
    }
    server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        sid:=strings.TrimPrefix(r.URL.Path,"/")
        r.SetPathValue("id",sid)
        g.stream(w,r,users[sid])
    }))
    defer server.Close()
    defer cancel()
    ready:=make(chan bool,len(users))
    done:=make(chan bool,len(users))
    for sid,a:=range users{
        go func(){
            req,_:=http.NewRequestWithContext(ctx,"GET",server.URL+"/"+sid,nil)
            resp,err:=server.Client().Do(req)
            if err!=nil{ready<-false;return}
            defer resp.Body.Close()
            scan:=bufio.NewScanner(resp.Body)
            if !scan.Scan()||scan.Text()!=": live"{ready<-false;return}
            ready<-true
            delta:=false
            for scan.Scan(){
                line:=scan.Text()
                if line=="event: done"{done<-delta;return}
                if strings.HasPrefix(line,"data: "){
                    var e core.TextEvent
                    if delta||json.Unmarshal([]byte(line[6:]),&e)!=nil||e.Text!=a.token{done<-false;return}
                    delta=true
                }
            }
            done<-false
        }()
    }
    for range users{if !<-ready{t.Fatal("stream failed to open")}}
    if os.Getenv("AGENUX_TEST_IDLE_SAMPLE")=="1"{
        duration:=3500*time.Millisecond
        if os.Getenv("AGENUX_TEST_EXTENDED")=="1"{duration=30*time.Second}
        before,pollStart:=introspections.Load(),polls.Load()
        start:=time.Now()
        time.Sleep(duration)
        n:=introspections.Load()-before
        t.Logf("idle=%s checks=%d checks_per_sec=%.2f polls=%d",duration,n,float64(n)/time.Since(start).Seconds(),polls.Load()-pollStart)
        if v.feed!=nil&&(n>int64(count)*(int64(duration/(5*time.Second))+2)||polls.Load()-pollStart<3){t.Fatal("heartbeat coalescing unavailable")}
    }
    start:=time.Now()
    for sid,a:=range users{
        if _,err:=svc.Submit(a.sessions,sid,"same-key",a.token,func(ctx context.Context)bool{return v.current(ctx,a)});err!=nil{t.Fatal(err)}
    }
    for range users{if !<-done{t.Fatal("incorrect or missing event")}}
    t.Log(count,"distinct TLS streams, one execution slot, all terminal events received in",time.Since(start))
}
