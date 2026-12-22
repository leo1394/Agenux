package consumerhttp

import (
    "agenux-cli/internal/core"
    "context"
    "encoding/base64"
    "encoding/json"
    "fmt"
    "io"
    "net/http"
    "net/http/httptest"
    "net/url"
    "strings"
    "sync/atomic"
    "testing"
    "time"
)

func nodeFixture(s string)string{return base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat(s,32)))}

func TestPrivateConsoleOrigin(t *testing.T){
    for _,bad:=range []string{"http://localhost","https://127.0.0.1/","https://host?","https://a@host","https://host#","https://host:0","https://host:65536","https://host/x","https://8.8.8.8","https://[::ffff:8.8.8.8]","https://100.128.1.1"}{
        if PrivateConsoleOrigin(bad){t.Fatal(bad)}
    }
    for _,good:=range []string{"https://localhost","https://100.70.0.1:443","https://[fd00::1]","https://10.0.0.1","https://[::1]:5443"}{
        if !PrivateConsoleOrigin(good){t.Fatal(good)}
    }
    if privateDialer().Control("tcp4","8.8.8.8:443",nil)==nil{t.Fatal("allowed public DNS result")}
    if _,_,err:=BindNode("https://localhost",strings.Repeat("!",43));err==nil{t.Fatal("invalid code")}
}

func TestNodeBindingAndReports(t *testing.T){
    secret,code,node,ref:=nodeFixture("s"),nodeFixture("c"),nodeFixture("n"),nodeFixture("r")
    var reports,decisions atomic.Int32
    revoked:=make(chan struct{})
    server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        if r.Method!="POST"{t.Error("unexpected method")}
        if r.URL.Path=="/nodes/v1/bind"{
            raw,_:=io.ReadAll(r.Body)
            if string(raw)!=`{"code":"`+code+`"}`||r.Header.Get("Authorization")!=""{t.Error("invalid bind payload")}
            fmt.Fprintf(w,`{"origin":"https://gateway","issuer":"https://issuer","audience":"aud","node_id":"%s","secret":"%s","console_tenants":["test"],"introspection_url":"https://other"}`,node,secret)
            return
        }
        u,p,ok:=r.BasicAuth()
        if !ok||u!="aud"||p!=secret{t.Error("missing Basic auth")}
        switch r.URL.Path{
        case "/nodes/v1/oauth/introspect","/nodes/v1/internal/v1/authorize","/nodes/v1/internal/v1/authorization-events":
            decisions.Add(1);w.WriteHeader(401)
        case "/nodes/v1/report":
            raw,_:=io.ReadAll(r.Body)
            var body struct{NodeID,Audience,Issuer string;Agents []agentReport}
            dec:=json.NewDecoder(strings.NewReader(string(raw)));dec.DisallowUnknownFields()
            if strings.Contains(string(raw),secret)||strings.Contains(string(raw),code)||dec.Decode(&body)!=nil||
                body.NodeID!=node||body.Audience!="aud"||body.Issuer!="https://issuer"||len(body.Agents)!=1{t.Error("unsafe report");return}
            switch reports.Add(1){
            case 1:fmt.Fprintf(w,`{"Refs":["%s"]}`,ref)
            case 2:
                used:=body.Agents[0].Status.Used
                if len(used)!=1||used[0]!=ref{t.Error("no usage feedback")}
                fmt.Fprint(w,`{"Refs":["malformed"]}`)
            case 3:w.WriteHeader(401);close(revoked)
            default:t.Error("continued after revocation")
            }
        default:t.Error("wrong endpoint")
        }
    }))
    defer server.Close()
    origin,c,err:=bindNode(server.URL,code,server.Client().Transport)
    if err!=nil||!c.AuthorizationEvents||c.IntrospectionURL!=server.URL+nodeIntrospection{t.Fatal("invalid binding",err)}
    v,err:=newVerifier(c,origin,core.Instance{});if err!=nil{t.Fatal(err)}
    tr:=v.client.Transport.(*http.Transport)
    tr.TLSClientConfig=server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
    defer tr.CloseIdleConnections()
    ctx:=context.Background()
    v.inspect(ctx,"test","")
    v.decision(ctx,v.authorizeEndpoint,url.Values{},"","")
    v.fetchEvent(ctx,url.Values{})
    if decisions.Load()!=3{t.Fatal("missing private calls")}
    stop:=v.startReports(func(_ context.Context,q statusQuery)[]agentReport{
        if reports.Load()>0&&(len(q.Refs)!=1||q.Refs[0]!=ref){t.Error("lost prior query")}
        return []agentReport{{ID:"test",Status:&core.AgentStatus{Slots:1,Used:q.Refs}}}
    },15*time.Millisecond)
    defer stop()
    select{case <-revoked:case <-time.After(3*time.Second):t.Fatal("reports timed out")}
    time.Sleep(45*time.Millisecond)
    for _,endpoint:=range []string{"https://localhost/oauth/introspect","https://8.8.8.8"+nodeIntrospection}{
        c.IntrospectionURL=endpoint
        if _,err=newVerifier(c,origin,core.Instance{});err==nil{t.Error("accepted modified endpoint")}
    }
}

func TestNodeBindingFailsClosed(t *testing.T){
    var calls atomic.Int32
    s:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        if r.URL.Path!="/nodes/v1/bind"{t.Error("redirect followed")}
        switch calls.Add(1){
        case 1:http.Redirect(w,r,"/leak",307)
        case 2:w.WriteHeader(401);fmt.Fprint(w,"private-error")
        default:fmt.Fprint(w,`{"secret":"private-error"}`)
        }
    }))
    defer s.Close()
    code:=nodeFixture("c")
    if _,_,err:=BindNode(s.URL,code);err==nil{t.Fatal("untrusted certificate accepted")}
    for i:=0;i<3;i++{
        _,_,err:=bindNode(s.URL,code,s.Client().Transport)
        if err==nil||strings.Contains(err.Error(),"private-error")||strings.Contains(err.Error(),code){t.Fatal("unsafe binding failure")}
    }
    if calls.Load()!=3{t.Fatal("unexpected requests")}
}
