package consumerhttp

import (
    "agenux-cli/internal/consumerstats"
    "agenux-cli/internal/identity"
    sessions "agenux-cli/internal/session"
    "agenux-cli/internal/core"
    "context"
    "encoding/base64"
    "encoding/json"
    "errors"
    "io"
    "net"
    "net/http"
    "net/url"
    "path/filepath"
    "reflect"
    "sync"
    "crypto/sha256"
    "slices"
    "strings"
    "time"

    security "agenux-cli/consumersecurity"
)

type Config struct {
    NodeID string
    Issuer, Audience, IntrospectionSocket, IntrospectionURL, Secret string
    Applications map[string]Application
    ConsoleTenants []string
    AuthorizationEvents bool
    AgentStatusSocket string
    Route *ServiceRoute
    tagPool bool
}

func(c Config)WorkerOnly()bool{
    return c.Route!=nil&&c.NodeID==""&&c.AgentStatusSocket==""&&c.Applications==nil&&c.ConsoleTenants==nil&&c.Secret==""&&c.Issuer==""&&
        c.Audience==""&&c.IntrospectionURL==""&&c.IntrospectionSocket==""
}

type Application struct {
    Tenant, App string
}

type grantedTools []string

// Private authorization decisions require an explicit array, including for chat.
func(g *grantedTools)UnmarshalJSON(data []byte)error{
    var names []string
    if json.Unmarshal(data,&names)!=nil||names==nil{return unauthorized}
    *g=names
    return nil
}

type claims struct {
    RejectedSelector json.RawMessage `json:"agent_ids,omitempty"`
    Tags serviceTags `json:"agent_tags"`
    MCP map[string][]string `json:"mcp_permissions"`
    Tools grantedTools `json:"mcp_tools"`
    Active bool
    Managed bool `json:"console_managed"`
    ProofHash string `json:"proof_hash"`
    Anonymous *bool
    Authorized int64 `json:"auth_time"`
    Iss, Aud, Sub, Scope string
    Client string `json:"client_id"`
    App string `json:"app_id"`
    Tenant string `json:"tenant_id"`
    Grant string `json:"grant_id"`
    TokenType string `json:"token_type"`
    Exp int64
    Cnf struct{JKT string}
}

type verifier struct {
    cfg Config
    tags serviceTags
    origin string
    pool,target,trust string
    instance core.Instance
    client http.Client
    endpoint string
    authorizeEndpoint string
    checks sync.Map
    feed *authorizationFeed
}

type authorization struct {
    decision claims
    tags serviceTags
    sessions sessions.Manager
    allowed map[string][]string
    toolsGranted grantedTools
    owner,grant,token,thumb,scope string
    granted string
    expires time.Time
    client string
}

var unauthorized=errors.New("invalid access token")
var unavailable=errors.New("authorization unavailable")
var forbidden=errors.New("insufficient scope")

func newVerifier(c Config,origin string,instance core.Instance)(*verifier,error){
    u,err:=url.Parse(origin)
    var tags serviceTags
    if c.Route!=nil{
        parsed,e:=parseServiceTags(c.Route.Tags);if e!=nil{return nil,e}
        if !c.WorkerOnly()||origin!=""||!privateDirectory(c.Route.Directory){return nil,core.ErrConfig}
        return workerVerifier(c,parsed,instance),nil
    }
    if c.tagPool&&c.Applications!=nil{return nil,errors.New("Applications is direct-only; assign AgentTags in Console")}
    if err!=nil || !security.HTTPS(origin) || u.Path!="" || !security.HTTPS(c.Issuer) || c.Audience=="" || len(c.Secret)<32 || (len(c.Applications)==0&&len(c.ConsoleTenants)==0&&!c.tagPool){return nil,errors.New("invalid resource configuration")}
    transport:=&http.Transport{MaxIdleConnsPerHost:16,IdleConnTimeout:time.Minute}
    endpoint:=c.IntrospectionURL
    if c.NodeID!=""{
        origin,ok:=strings.CutSuffix(endpoint,nodeIntrospection)
        if !ok||!PrivateConsoleOrigin(origin)||!nodeToken(c.NodeID)||!nodeToken(c.Secret)||c.IntrospectionSocket!=""{return nil,core.ErrConfig}
        transport.DialContext=privateDialer().DialContext
    }
    if c.IntrospectionSocket!=""{
        if !filepath.IsAbs(c.IntrospectionSocket) || endpoint!=""{return nil,errors.New("expected a single private introspection endpoint")}
        endpoint="http://localhost/oauth/introspect"
        transport.DialContext=func(ctx context.Context,network,address string)(net.Conn,error){
            return (&net.Dialer{}).DialContext(ctx,"unix",c.IntrospectionSocket)
        }
    }else if !security.HTTPS(endpoint){return nil,errors.New("invalid introspection URL")}
    client:=http.Client{Timeout:1500*time.Millisecond,Transport:transport,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
    private,err:=url.Parse(endpoint)
    if err!=nil||private.RawPath!=""||!strings.HasSuffix(private.Path,"/oauth/introspect"){return nil,errors.New("private URL must end in /oauth/introspect")}
    private.Path=strings.TrimSuffix(private.Path,"/oauth/introspect")+"/internal/v1/authorize"
    return &verifier{cfg:c,tags:tags,origin:origin,instance:instance,client:client,endpoint:endpoint,authorizeEndpoint:private.String()},nil
}

func(v *verifier)inspect(ctx context.Context,token,scope string)(authorization,error){
    if v.cfg.Route!=nil{return v.exchange(ctx,exchangeRequest{Recheck:token,Scope:scope})}
    body:=url.Values{"token":{token},"token_type_hint":{"access_token"}}
    return v.decision(ctx,v.endpoint,body,scope,"")
}

// Console provisioning is opt-in and cannot override a static application
// or grant access to uploads or a named user's identity.
func(cfg Config)allowsApplication(c claims)bool{
    access:=core.ToolAccess{Allowed:c.MCP,Scopes:strings.Fields(c.Scope),Granted:c.Tools}
    if !access.ValidGrant(){return false}
    app,configured:=cfg.Applications[c.Client]
    if !c.Managed{
        if !cfg.tagPool{return configured&&app.Tenant==c.Tenant&&app.App==c.App}
        if cfg.Applications!=nil{return false}
        raw,err:=base64.RawURLEncoding.Strict().DecodeString(c.Client)
        return len(c.Client)==43&&err==nil&&len(raw)==32
    }
    if configured||!slices.Contains(cfg.ConsoleTenants,c.Tenant)||c.Anonymous==nil||!*c.Anonymous||
        len(c.Client)!=43||c.App!="console-"+c.Client{return false}
    raw,err:=base64.RawURLEncoding.Strict().DecodeString(c.Client)
    if err!=nil||len(raw)!=32{return false}
    for _,other:=range cfg.Applications{if other.Tenant==c.Tenant&&other.App==c.App{return false}}
    seen:=map[string]bool{}
    builtin:=false
    for _,scope:=range access.Scopes{
        if seen[scope]{return false}
        seen[scope]=true
        switch scope{
        case "session:create","session:read","chat:send":
        case "mcp:discover","mcp:invoke":
        default:
            if !core.IsBuiltinScope(scope){return false}
            builtin=true
        }
    }
    if len(seen)==0{return false}
    if !builtin&&len(c.MCP)==0{return !seen["mcp:discover"]&&!seen["mcp:invoke"]}
    return seen["mcp:discover"]&&seen["mcp:invoke"]
}

func(v *verifier)decision(ctx context.Context,endpoint string,body url.Values,scope,thumb string)(authorization,error){
    var empty authorization
    req,err:=http.NewRequestWithContext(ctx,"POST",endpoint,strings.NewReader(body.Encode()))
    if err!=nil{return empty,unavailable}
    req.SetBasicAuth(v.cfg.Audience,v.cfg.Secret)
    req.Header.Set("Content-Type","application/x-www-form-urlencoded")
    consumerstats.Decisions.Add(1)
    resp,err:=v.client.Do(req)
    if err!=nil{return empty,unavailable}
    defer resp.Body.Close()
    // A full grant can carry up to 64 additional 63-byte service labels.
    limit:=16384
    if v.cfg.tagPool{limit+=64*66+32}
    data,err:=io.ReadAll(io.LimitReader(resp.Body,int64(limit+1)))
    var c claims
    if err!=nil || len(data)>limit || resp.StatusCode!=200 || json.Unmarshal(data,&c)!=nil{return empty,unavailable}
    if !c.Active || c.Iss!=v.cfg.Issuer || c.Aud!=v.cfg.Audience || c.Exp<=time.Now().Unix() ||
        c.Sub=="" || c.Grant=="" || c.Cnf.JKT=="" || c.TokenType!="DPoP" ||
        c.Tenant=="" || c.App=="" || !v.cfg.allowsApplication(c){return empty,unauthorized}
    if thumb!=""{
        // An ordinary introspection response is never a proof reservation.
        if c.ProofHash!=security.ProofDigest(body.Get("proof")){return empty,unavailable}
        if c.Cnf.JKT!=thumb{return empty,unauthorized}
    }
    if c.RejectedSelector!=nil||!c.Tags.valid()||v.cfg.tagPool&&len(c.Tags)==0{return empty,forbidden}
    if v.pool!=""{
        c.Iss,c.Aud,c.ProofHash=v.trust,v.pool,""
    }
    return v.bind(c,body.Get("token"),scope)
}

func(v *verifier)bind(c claims,token,scope string)(authorization,error){
    var empty authorization
    if c.Exp<=time.Now().Unix()||!c.Active||c.Tools==nil{return empty,unauthorized}
    expires:=time.Unix(c.Exp,0)
    subject:=identity.ConsumerSubject(c.Iss,c.Tenant,c.App,c.Sub,c.Aud,c.Scope,expires)
    subject=subject.WithClaimProof(c.Client,c.Cnf.JKT,c.Anonymous,c.Authorized)
    manager,err:=v.instance.Sessions(subject,identity.Action(scope))
    if err!=nil{return empty,forbidden}
    a:=authorization{decision:c,sessions:manager,owner:manager.Owner(),grant:c.Grant,token:token,thumb:c.Cnf.JKT,scope:scope,granted:c.Scope,expires:expires,
        client:c.Client,allowed:c.MCP,toolsGranted:c.Tools,tags:c.Tags}
    if len(v.tags)>0&&!a.permits(v.tags){return empty,forbidden}
    return a,nil
}

// Share only simultaneous introspections. Each waiter still compares the
// complete decision against its own grant. DPoP proof reservations never join.
type inspection struct{
    done chan struct{}
    now authorization
    err error
}

func(v *verifier)current(ctx context.Context,a authorization)bool{
    for range 2{
        gen,_:=v.feed.snapshot()
        if !v.checkCurrent(ctx,a,gen){return false}
        if after,_:=v.feed.snapshot();gen==after{return true}
    }
    return false
}

func(v *verifier)checkCurrent(ctx context.Context,a authorization,gen uint64)bool{
    if !time.Now().Before(a.expires){return false}
    key:=struct{token [32]byte;scope string;generation uint64}{sha256.Sum256([]byte(a.token)),a.scope,gen}
    value,joined:=v.checks.LoadOrStore(key,&inspection{done:make(chan struct{})})
    check:=value.(*inspection)
    if joined{
        select{case <-ctx.Done():return false;case <-check.done:}
    }else{
        check.now,check.err=v.inspect(ctx,a.token,a.scope)
        v.checks.Delete(key)
        close(check.done)
    }
    return check.err==nil&&ctx.Err()==nil&&a.matches(check.now)
}

func(a authorization)matches(now authorization)bool{
    return time.Now().Before(a.expires) && now.owner==a.owner && now.client==a.client && now.grant==a.grant && now.thumb==a.thumb && now.granted==a.granted &&
        now.expires.Equal(a.expires) && reflect.DeepEqual(now.allowed,a.allowed) && reflect.DeepEqual(now.toolsGranted,a.toolsGranted)
}

func(v *verifier)authorize(r *http.Request,scope string)(authorization,error){
    var empty authorization
    if v.cfg.Route!=nil{
        if len(r.Header.Values(ticketHeader))!=1||r.URL.RawPath!=""{return empty,unauthorized}
        return v.exchange(r.Context(),exchangeRequest{Ticket:r.Header.Get(ticketHeader),Method:r.Method,Path:r.URL.EscapedPath(),Scope:scope})
    }
    method,token,ok:=strings.Cut(r.Header.Get("Authorization")," ")
    if !ok || !strings.EqualFold(method,"DPoP") || token=="" || len(token)>8192 || strings.ContainsAny(token," \t") ||
        len(r.Header.Values("Authorization"))!=1 || len(r.Header.Values("DPoP"))!=1 || r.URL.RawPath!="" {return empty,unauthorized}
    proof,uri:=r.Header.Get("DPoP"),v.origin+r.URL.EscapedPath()
    thumb,err:=security.CheckResource(proof,r.Method,uri,token)
    if err!=nil{return empty,unauthorized}
    body:=url.Values{"token":{token},"proof":{proof},"method":{r.Method},"uri":{uri}}
    return v.decision(r.Context(),v.authorizeEndpoint,body,scope,thumb)
}
