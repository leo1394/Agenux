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
    c:=claims{Tools:grantedTools{},Active:true,Iss:"https://issuer.test",Aud:"instance",Sub:"alice",Client:"guard",App:"guard",Tenant:"tenant",Grant:"g",TokenType:"DPoP",Scope:"session:read",Exp:time.Now().Unix()+300}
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
    c:=claims{Tools:grantedTools{},Active:true,Iss:"https://issuer.test",Aud:"api",Sub:"alice",Client:"app",App:"a",Tenant:"t",Grant:"g",TokenType:"DPoP",Scope:"session:read",Exp:time.Now().Unix()+60}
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

func TestConsoleApplicationBoundary(t *testing.T){
    yes,no:=true,false
    id:=strings.Repeat("A",43)
    c:=claims{Tools:grantedTools{},Client:id,App:"console-"+id,Tenant:"tenant",Managed:true,Anonymous:&yes,Scope:"session:create chat:send session:read"}
    cfg:=Config{}
    if cfg.allowsApplication(c){t.Fatal("accepted without explicit tenant")}
    cfg.ConsoleTenants=[]string{"tenant"}
    if !cfg.allowsApplication(c){t.Fatal("managed application rejected")}
    original:=c
    for _,change:=range []func(){
        func(){c.Tenant="other"},func(){c.App="guard"},func(){c.Managed=false},
        func(){c.Anonymous=nil},func(){c.Anonymous=&no},func(){c.Scope+=" shell:run"},
        func(){c.Scope+=" attachment:read"},func(){c.MCP=map[string][]string{"host":{"write"}}},
        func(){c.Client="invalid";c.App="console-invalid"},
    }{
        c=original
        change()
        if cfg.allowsApplication(c){t.Fatal("accepted invalid managed application")}
    }
    cfg.Applications=map[string]Application{"existing":{"tenant",original.App}}
    if cfg.allowsApplication(original){t.Fatal("shared storage with static registration")}
}

func TestConsoleMCPBoundary(t *testing.T){
    yes:=true
    id:=strings.Repeat("A",43)
    cfg:=Config{ConsoleTenants:[]string{"tenant"}}
    const base="session:create session:read chat:send mcp:discover mcp:invoke"
    c:=claims{Tools:grantedTools{},Client:id,App:"console-"+id,Tenant:"tenant",Managed:true,Anonymous:&yes,Scope:base}
    if cfg.allowsApplication(c){t.Fatal("empty tool policy")}
    c.Scope+=" workspace:read"
    c.Tools=grantedTools{"builtin/workspace_read"}
    if !cfg.allowsApplication(c){t.Fatal("built-in only")}
    c.MCP=map[string][]string{"guard":{"guard_usage","guard_status","guard_services","guard_enable_protection","guard_start","guard_operation_status","guard_diagnostics"}}
    for _,name:=range c.MCP["guard"]{c.Tools=append(c.Tools,"guard/"+name)}
    if !cfg.allowsApplication(c){t.Fatal("mixed policy")}
    c.Tools=c.Tools[1:]
    c.Scope=base
    if !cfg.allowsApplication(c){t.Fatal("extension only")}
    for _,scope:=range []string{"chat:send","mcp:invoke","mcp:discover",base+" attachment:upload",base+" mcp:invoke",base+" workspace:admin"}{
        c.Scope=scope
        if cfg.allowsApplication(c){t.Fatal(scope)}
    }
    c.Scope=base
    for _,bad:=range []map[string][]string{{"Builtin":{"read"}},{"guard":{"shell_exec"}},{"g.h":{"read"}},{"guard":{}},{"guard":{"*"}},{"guard":{"x","x"}}}{
        c.MCP=bad
        if cfg.allowsApplication(c){t.Fatal(bad)}
    }
    cfg.Applications=map[string]Application{id:{"tenant",c.App}}
    c.MCP=map[string][]string{"guard":{"guard_status"}}
    c.Tools=grantedTools{"guard/guard_status"}
    if cfg.allowsApplication(c){t.Fatal("overrode static client")}
    c.Managed=false
    if !cfg.allowsApplication(c){t.Fatal("static client rejected")}
}

func TestApplicationUIGrants(t *testing.T){
    yes:=true
    id:=strings.Repeat("A",43)
    cfg:=Config{ConsoleTenants:[]string{"tenant"}}
    const base="session:read chat:send mcp:discover mcp:invoke"
    c:=claims{Tools:grantedTools{},Client:id,App:"console-"+id,Tenant:"tenant",Managed:true,Anonymous:&yes}
    for _,scope:=range []string{"app:inspect","app:execute","app:snapshot","app:inspect app:execute app:snapshot"}{
        c.Scope=base+" "+scope
        c.Tools=grantedTools{}
        for _,v:=range strings.Fields(scope){c.Tools=append(c.Tools,"builtin/"+strings.ReplaceAll(v,":","_"))}
        if !cfg.allowsApplication(c){t.Fatal("UI-only grant denied",scope)}
    }
    for _,scope:=range []string{"mcp:discover app:inspect","mcp:invoke app:execute",base+" app:wait",base+" app:*",base+" app:snapshot app:snapshot"}{
        c.Scope=scope
        if cfg.allowsApplication(c){t.Fatal("invalid UI grant",scope)}
    }
    c.Scope=base+" app:inspect"
    for _,managed:=range []bool{true,false}{
        c.Managed=managed
        if !managed{cfg.Applications=map[string]Application{id:{"tenant",c.App}}}
        c.MCP=map[string][]string{"guard":{"guard_usage","guard_status","guard_services","guard_enable_protection","guard_start","guard_operation_status","guard_diagnostics"}}
        c.Tools=grantedTools{"builtin/app_inspect"}
        for _,name:=range c.MCP["guard"]{c.Tools=append(c.Tools,"guard/"+name)}
        if !cfg.allowsApplication(c){t.Fatal("mixed grant denied",managed)}
        for _,name:=range []string{"app_inspect","app_wait","app_execute","app_snapshot","APP_EXECUTE"}{
            c.MCP=map[string][]string{"guard":{name}}
            if cfg.allowsApplication(c){t.Fatal("impersonated built-in",managed,name)}
        }
    }
}

func TestManagedMCPRecheck(t *testing.T){
    yes:=true
    id:=strings.Repeat("A",43)
    c:=claims{Tools:grantedTools{},Active:true,Managed:true,Anonymous:&yes,Iss:"https://issuer.test",Aud:"instance",Sub:"device",Client:id,App:"console-"+id,Tenant:"tenant",Grant:"g",TokenType:"DPoP",Scope:"session:read chat:send mcp:discover mcp:invoke",Exp:time.Now().Unix()+300}
    c.Cnf.JKT="key"
    c.MCP=map[string][]string{"guard":{"guard_status","guard_services"}}
    c.Scope+=" app:inspect"
    c.Tools=grantedTools{"builtin/app_inspect","guard/guard_status","guard/guard_services"}
    server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){json.NewEncoder(w).Encode(c)}))
    defer server.Close()
    instance,err:=core.ResolveInstance(identity.Consumer,c.Aud,"pi");if err!=nil{t.Fatal(err)}
    v:=verifier{instance:instance,cfg:Config{Audience:c.Aud,Issuer:c.Iss,ConsoleTenants:[]string{"tenant"}},client:*server.Client(),endpoint:server.URL}
    ctx:=context.Background()
    a,err:=v.inspect(ctx,"opaque","chat:send")
    if err!=nil||!v.current(ctx,a){t.Fatal("managed application denied",err)}
    tools:=a.tools()
    if tools.Client!=id||len(tools.Allowed)!=1||strings.Join(tools.Allowed["guard"]," ")!="guard_status guard_services"||strings.Join(tools.Scopes," ")!=c.Scope{t.Fatal("tool permissions changed")}
    if len(tools.Granted)!=3||tools.Granted[0]!="builtin/app_inspect"{t.Fatal("lost per-tool grant")}
    c.Tools[0]="builtin/app_wait"
    if v.current(ctx,a){t.Fatal("continued with changed tool under same scope")}
    c.Tools[0]="builtin/app_inspect"
    c.Tools=c.Tools[1:]
    c.Scope=strings.TrimSuffix(c.Scope," app:inspect")
    if v.current(ctx,a){t.Fatal("continued with revoked UI scope")}
    c.Scope=a.granted
    c.Tools=grantedTools{"builtin/app_inspect","guard/guard_status"}
    c.MCP["guard"]=[]string{"guard_status"}
    if v.current(ctx,a){t.Fatal("continued with stale tools")}
    c.Active=false
    if v.current(ctx,a){t.Fatal("continued after revocation")}
}

func TestPrivateToolGrantBoundary(t *testing.T){
    yes:=true
    id:=strings.Repeat("A",43)
    const base="session:create session:read chat:send"
    const mixed=base+" mcp:discover mcp:invoke app:inspect"
    cfg:=Config{ConsoleTenants:[]string{"tenant"}}
    c:=claims{Tools:grantedTools{},Client:id,App:"console-"+id,Tenant:"tenant",Anonymous:&yes}
    for _,managed:=range []bool{true,false}{
        c.Managed=managed
        if !managed{cfg.Applications=map[string]Application{id:{"tenant",c.App}}}
        c.Scope=mixed
        c.MCP=map[string][]string{"guard":{"guard_usage"}}
        for _,tools:=range []grantedTools{
            {"builtin/app_inspect","guard/guard_usage"},{"builtin/app_wait","guard/guard_usage"},
        }{
            c.Tools=tools
            if !cfg.allowsApplication(c){t.Fatal("valid tool decision denied",managed,tools)}
        }
        for _,tools:=range []grantedTools{
            nil,{},{"builtin/app_inspect"},{"guard/guard_usage"},{"builtin/app_execute","guard/guard_usage"},
            {"builtin/app_wait","guard/guard_start"},{"builtin/app_wait","guard/guard_usage","guard/guard_usage"},
            {"builtin/unknown","guard/guard_usage"},{"builtin/app_inspect","other/guard_usage"},
        }{
            c.Tools=tools
            if cfg.allowsApplication(c){t.Fatal("inconsistent decision accepted",managed,tools)}
        }
        c.Scope=base
        c.MCP=nil
        c.Tools=grantedTools{}
        if !cfg.allowsApplication(c){t.Fatal("chat-only grant rejected")}
    }
    var decoded claims
    if json.Unmarshal([]byte(`{"mcp_tools":[]}`),&decoded)!=nil||decoded.Tools==nil{t.Fatal("empty decision became legacy")}
    if json.Unmarshal([]byte(`{"mcp_tools":null}`),&decoded)==nil{t.Fatal("null decision became legacy")}
}
