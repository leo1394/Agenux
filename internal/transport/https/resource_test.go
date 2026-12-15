package consumerhttp

import (
    "agenux-cli/internal/core"
    "agenux-cli/internal/identity"
    "context"
    "strings"
    "encoding/json"
    "net/http"
    "net/url"
    "net/http/httptest"
    "testing"
    "time"
)

func TestIntrospectionIsolation(t *testing.T){
    c:=claims{Active:true,Iss:"https://issuer.test",Aud:"instance",Sub:"alice",Client:"guard",App:"guard",Tenant:"tenant",Grant:"g",TokenType:"DPoP",Scope:"session:read",Exp:time.Now().Unix()+300}
    c.Cnf.JKT="key"
    server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        user,secret,ok:=r.BasicAuth()
        if !ok || user!="instance" || secret!="shared-test-secret" || r.FormValue("token")!="opaque"{w.WriteHeader(401);return}
        json.NewEncoder(w).Encode(c)
    }))
    defer server.Close()
    instance,err:=core.ResolveInstance(identity.Consumer,c.Aud,"pi");if err!=nil{t.Fatal(err)}
    v:=verifier{instance:instance,cfg:Config{Audience:"instance",Issuer:c.Iss,Secret:"shared-test-secret",Applications:map[string]Application{"guard":{"tenant","guard"}}},client:*server.Client(),endpoint:server.URL}
    inspect:=func()(authorization,error){return v.inspect(context.Background(),"opaque","session:read")}
    a,err:=inspect()
    if err!=nil{t.Fatal(err)}
    c.Sub="bob"
    b,err:=inspect()
    if err!=nil || a.owner==b.owner{t.Fatal("distinct subjects share storage")}
    original:=c
    for _,change:=range []func(){
        func(){c.Iss="other"},func(){c.Aud="other"},func(){c.App="other"},func(){c.Tenant="other"},
        func(){c.Cnf.JKT=""},func(){c.Scope="session:read-more"},func(){c.Active=false},func(){c.Exp=0},
    }{
        c=original
        change()
        if _,err:=inspect();err==nil{t.Fatal("invalid introspection accepted")}
    }
}

func TestPrivateResourceEndpoint(t *testing.T){
    cfg:=Config{Audience:"api",Issuer:"https://issuer.test",Secret:strings.Repeat("s",32),Applications:map[string]Application{"app":{"t","a"}}}
    instance,err:=core.ResolveInstance(identity.Consumer,cfg.Audience,"pi");if err!=nil{t.Fatal(err)}
    cfg.IntrospectionSocket="/run/private.sock"
    v,err:=newVerifier(cfg,"https://api.test",instance)
    if err!=nil||v.authorizeEndpoint!="http://localhost/internal/v1/authorize"{t.Fatal("socket route",err)}
    cfg.IntrospectionSocket=""
    cfg.IntrospectionURL="https://private.test/console/oauth/introspect"
    v,err=newVerifier(cfg,"https://api.test",instance)
    if err!=nil||v.authorizeEndpoint!="https://private.test/console/internal/v1/authorize"{t.Fatal("TLS route",err)}
    cfg.IntrospectionURL="https://private.test/oauth/token"
    if _,err=newVerifier(cfg,"https://api.test",instance);err==nil{t.Fatal("invalid private endpoint")}
}

func TestIntrospectionCannotReplaceResourceAuthorization(t *testing.T){
    c:=claims{Active:true,Iss:"https://issuer.test",Aud:"api",Sub:"alice",Client:"app",App:"a",Tenant:"t",Grant:"g",TokenType:"DPoP",Scope:"session:read",Exp:time.Now().Unix()+60}
    c.Cnf.JKT="bound"
    issuer:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){json.NewEncoder(w).Encode(c)}))
    defer issuer.Close()
    instance,err:=core.ResolveInstance(identity.Consumer,c.Aud,"pi");if err!=nil{t.Fatal(err)}
    v:=verifier{instance:instance,cfg:Config{Issuer:c.Iss,Audience:c.Aud,Applications:map[string]Application{"app":{"t","a"}}},client:*issuer.Client()}
    body:=url.Values{"token":{"test"},"proof":{"signed"}}
    for _,hash:=range []string{"","stale"}{
        c.ProofHash=hash
        if _,err=v.decision(context.Background(),issuer.URL,body,c.Scope,"bound");err!=unavailable{t.Fatal("unbound decision",err)}
    }
}
