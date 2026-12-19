package consumerhttp

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/core"
    "agenux-cli/internal/identity"
    sessions "agenux-cli/internal/session"
    "context"
    "crypto/ecdsa"
    "crypto/elliptic"
    "crypto/rand"
    "crypto/sha256"
    "encoding/base64"
    "encoding/json"
    "net/http"
    "net/http/httptest"
    "os"
    "strings"
    "sync/atomic"
    "testing"
    "time"
)

type testCLIBroker struct{
    root,audience string
    calls atomic.Int32
}

func(b *testCLIBroker)Binding()(string,string,string){return "pi-main","1440ccba-26d1-4be1-891f-ef9849f54519","pi"}
func(b *testCLIBroker)InputMedia()[]string{return nil}
func(b *testCLIBroker)InputModes()map[string]string{return nil}
func(b *testCLIBroker)BeginInput(h sessions.TextHandle,id string,files []attachment.File)(execution.TextInvocation,error){
    if !h.CanSend(b.root,b.audience,id)||len(files)!=0{return nil,execution.ErrIsolation}
    return b,nil
}
func(b *testCLIBroker)Close(){}
func(b *testCLIBroker)Complete(ctx context.Context,row *sessions.TextSession,bind func(string,string)error,emit func(string)error)error{
    if err:=ctx.Err();err!=nil{return err}
    n:=int(b.calls.Add(1))
    if n==1{
        if err:=bind("pi","demo");err!=nil{return err}
    }
    if row.Agent!="pi"||row.Model!="demo"{return execution.ErrIsolation}
    turns:=execution.ModelTurns(ctx,row.Turns)
    if row.Turns[0].Input!="first"{return execution.ErrIsolation}
    if n==1&&row.Turns[0].PageDigest!=""{
        if !strings.Contains(turns[0].Input,`"pane":"home"`)||!strings.HasSuffix(turns[0].Input,"\nfirst"){return execution.ErrIsolation}
    }
    input,err:=adapter.Lookup("pi").PrepareInput(turns,nil);if err!=nil{return err}
    var history []struct{Role,Content string}
    if json.Unmarshal(input.History,&history)!=nil||len(history)!=2*n-1||history[0].Content!=turns[0].Input||
        n==2&&(history[1].Role!="assistant"||history[1].Content!="answer"||history[2].Content!="second"){return execution.ErrIsolation}
    return emit("answer")
}

func(*testCLIBroker)Capacity()int{return 1}

func TestResourceToSharedRuntime(t *testing.T){
    t.Run("exclusive",func(t *testing.T){testResourceRuntime(t,nil)})
    t.Run("scheduled",func(t *testing.T){testResourceRuntime(t,&core.Schedule{MaxPending:4,MaxPendingBytes:1<<20,QueueSeconds:5})})
}

func testResourceRuntime(t *testing.T,schedule *core.Schedule){
    key,err:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader);if err!=nil{t.Fatal(err)}
    enc:=base64.RawURLEncoding.EncodeToString
    digest:=func(data []byte)string{h:=sha256.Sum256(data);return enc(h[:])}
    jwk:=map[string]string{"kty":"EC","crv":"P-256","x":enc(key.X.FillBytes(make([]byte,32))),"y":enc(key.Y.FillBytes(make([]byte,32)))}
    pub,_:=json.Marshal(jwk)
    header,_:=json.Marshal(map[string]any{"alg":"ES256","typ":"dpop+jwt","jwk":jwk})
    var revoked atomic.Bool
    issuer:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        sub:=r.FormValue("token")
        c:=claims{Tools:grantedTools{},Active:!revoked.Load(),Iss:"https://issuer.test",Aud:"resource",Client:"app",Tenant:"t",App:"app",Sub:sub,Grant:"grant",TokenType:"DPoP",
            Scope:"session:create session:read chat:send",Exp:time.Now().Unix()+300}
        if sub=="read"{c.Scope="session:read"}
        c.Cnf.JKT=digest(pub)
        if r.URL.Path=="/internal/v1/authorize"{
            if r.FormValue("method")!="POST"||!strings.HasPrefix(r.FormValue("uri"),"https://example.test/v1/")||r.FormValue("proof")==""{t.Error("missing resource binding")}
            c.ProofHash=digest([]byte(r.FormValue("proof")))
        }else if r.URL.Path!="/oauth/introspect"||r.FormValue("proof")!=""{t.Error("unexpected private request")}
        json.NewEncoder(w).Encode(c)
    }))
    defer issuer.Close()
    cfg:=Config{Audience:"resource",Issuer:"https://issuer.test",Applications:map[string]Application{"app":{"t","app"}}}
    origin:="https://example.test"
    root:=t.TempDir()
    if err=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
    broker:=&testCLIBroker{root:root,audience:cfg.Audience}
    svc,err:=core.OpenTextService(cfg.Audience,root,broker,core.Limits{Owner:core.Limit{DailyTurns:2},Scheduler:schedule});if err!=nil{t.Fatal(err)}
    defer svc.Close()
    v:=&verifier{cfg:cfg,origin:origin,instance:svc.Instance(),client:*issuer.Client(),endpoint:issuer.URL+"/oauth/introspect",authorizeEndpoint:issuer.URL+"/internal/v1/authorize"}
    g:=gateway{auth:v,service:svc}
    routes:=g.routes()
    post:=func(token,path,body,id string,want int)string{
        uri:=origin+path
        req:=httptest.NewRequest("POST",uri,strings.NewReader(body))
        payload,_:=json.Marshal(map[string]any{"jti":randomID(),"iat":time.Now().Unix(),"htm":"POST","htu":uri,"ath":digest([]byte(token))})
        text:=enc(header)+"."+enc(payload);h:=sha256.Sum256([]byte(text))
        r,s,e:=ecdsa.Sign(rand.Reader,key,h[:]);if e!=nil{t.Fatal(e)}
        req.Header.Set("DPoP",text+"."+enc(append(r.FillBytes(make([]byte,32)),s.FillBytes(make([]byte,32))...)))
        req.Header.Set("Authorization","DPoP "+token)
        req.Header.Set("Idempotency-Key",id)
        out:=httptest.NewRecorder();routes.ServeHTTP(out,req)
        if out.Code!=want{t.Fatalf("%s status %d, want %d",path,out.Code,want)}
        var response struct{ID string};json.Unmarshal(out.Body.Bytes(),&response);return response.ID
    }
    id:=post("alice","/v1/sessions","{}","",201)
    path:="/v1/sessions/"+id+"/messages"
    post("read","/v1/sessions","{}","",403)
    post("alice",path,`{"text":"first","HTTPSSlotMode":"exclusive"}`,"override",400)
    post("bob",path,"{\"text\":\"first\"}","one",404)
    wait:=func(message string){
        a,e:=v.inspect(context.Background(),"alice","session:read");if e!=nil{t.Fatal(e)}
        deadline:=time.Now().Add(4*time.Second)
        for time.Now().Before(deadline){
            items,e:=svc.Events(a.sessions,id,&core.TextCursor{});if e!=nil{t.Fatal(e)}
            if len(items)>0&&items[len(items)-1].Message==message&&items[len(items)-1].Kind=="done"{return}
            time.Sleep(10*time.Millisecond)
        }
        t.Fatal("turn blocked")
    }
    post("alice",path,`{"text":"first","app_context":{"pane":"home","role":"admin"}}`,"one",400)
    first:=post("alice",path,`{"text":"first","app_context":{"pane":"home","truncated":false}}`,"one",202);wait(first)
    if first==""||post("alice",path,`{"text":"first","app_context":{"truncated":false,"pane":"home"}}`,"one",202)!=first{t.Fatal("idempotency")}
    post("alice",path,`{"text":"first","app_context":{"pane":"other"}}`,"one",409)
    post("alice",path,`{"text":"first"}`,"one",409)
    second:=post("alice",path,"{\"text\":\"second\"}","two",202);wait(second)
    post("alice",path,"{\"text\":\"third\"}","three",429)
    a,err:=v.inspect(context.Background(),"alice","session:read");if err!=nil{t.Fatal(err)}
    if c,e:=svc.Capabilities(a.sessions);e!=nil||!c.AppContext{t.Fatal("missing app context capability",e)}
    h,err:=a.sessions.Text(root,id,identity.ReadSession);if err!=nil{t.Fatal(err)}
    events,err:=svc.Events(a.sessions,id,&core.TextCursor{})
    if err!=nil||len(events)!=4||events[3].Kind!="done"||broker.calls.Load()!=2{t.Fatal("persisted events",err)}
    if h.CanSend(root,cfg.Audience,id){t.Fatal("read handle acquired send authority")}
    revoked.Store(true)
    post("alice","/v1/sessions","{}","",401)
}
