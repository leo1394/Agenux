package consumerhttp

import (
    "agenux-cli/internal/identity"
    sessions "agenux-cli/internal/session"
    "agenux-cli/internal/core"
    "context"
    "encoding/json"
    "errors"
    "io"
    "net"
    "net/http"
    "net/url"
    "path/filepath"
    "reflect"
    "strings"
    "time"

    security "agenux-cli/consumersecurity"
)

type Config struct {
    Issuer, Audience, IntrospectionSocket, IntrospectionURL, Secret string
    Applications map[string]Application
}

type Application struct {
    Tenant, App string
}

type claims struct {
    MCP map[string][]string `json:"mcp_permissions"`
    Active bool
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
    origin string
    instance core.Instance
    client http.Client
    endpoint string
    authorizeEndpoint string
}

type authorization struct {
    sessions sessions.Manager
    allowed map[string][]string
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
    if err!=nil || !security.HTTPS(origin) || u.Path!="" || !security.HTTPS(c.Issuer) || c.Audience=="" || len(c.Secret)<32 || len(c.Applications)==0{return nil,errors.New("invalid resource configuration")}
    transport:=&http.Transport{MaxIdleConnsPerHost:16,IdleConnTimeout:time.Minute}
    endpoint:=c.IntrospectionURL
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
    return &verifier{cfg:c,origin:origin,instance:instance,client:client,endpoint:endpoint,authorizeEndpoint:private.String()},nil
}

func(v *verifier)inspect(ctx context.Context,token,scope string)(authorization,error){
    body:=url.Values{"token":{token},"token_type_hint":{"access_token"}}
    return v.decision(ctx,v.endpoint,body,scope,"")
}

func(v *verifier)decision(ctx context.Context,endpoint string,body url.Values,scope,thumb string)(authorization,error){
    var empty authorization
    req,err:=http.NewRequestWithContext(ctx,"POST",endpoint,strings.NewReader(body.Encode()))
    if err!=nil{return empty,unavailable}
    req.SetBasicAuth(v.cfg.Audience,v.cfg.Secret)
    req.Header.Set("Content-Type","application/x-www-form-urlencoded")
    resp,err:=v.client.Do(req)
    if err!=nil{return empty,unavailable}
    defer resp.Body.Close()
    data,err:=io.ReadAll(io.LimitReader(resp.Body,16385))
    var c claims
    if err!=nil || len(data)>16384 || resp.StatusCode!=200 || json.Unmarshal(data,&c)!=nil{return empty,unavailable}
    app,ok:=v.cfg.Applications[c.Client]
    if !c.Active || c.Iss!=v.cfg.Issuer || c.Aud!=v.cfg.Audience || c.Exp<=time.Now().Unix() ||
        c.Sub=="" || c.Grant=="" || c.Cnf.JKT=="" || c.TokenType!="DPoP" || !ok ||
        c.Tenant=="" || c.App=="" || app.Tenant!=c.Tenant || app.App!=c.App{return empty,unauthorized}
    if thumb!=""{
        // An ordinary introspection response is never a proof reservation.
        if c.ProofHash!=security.ProofDigest(body.Get("proof")){return empty,unavailable}
        if c.Cnf.JKT!=thumb{return empty,unauthorized}
    }
    expires:=time.Unix(c.Exp,0)
    subject:=identity.ConsumerSubject(c.Iss,c.Tenant,c.App,c.Sub,c.Aud,c.Scope,expires)
    subject=subject.WithClaimProof(c.Client,c.Cnf.JKT,c.Anonymous,c.Authorized)
    manager,err:=v.instance.Sessions(subject,identity.Action(scope))
    if err!=nil{return empty,forbidden}
    return authorization{sessions:manager,owner:manager.Owner(),grant:c.Grant,token:body.Get("token"),thumb:c.Cnf.JKT,scope:scope,granted:c.Scope,expires:expires,
        client:c.Client,allowed:c.MCP},nil
}

func(v *verifier)current(ctx context.Context,a authorization)bool{
    if !time.Now().Before(a.expires){return false}
    now,err:=v.inspect(ctx,a.token,a.scope)
    return err==nil && now.owner==a.owner && now.client==a.client && now.grant==a.grant && now.thumb==a.thumb && now.granted==a.granted && reflect.DeepEqual(now.allowed,a.allowed)
}

func(v *verifier)authorize(r *http.Request,scope string)(authorization,error){
    var empty authorization
    method,token,ok:=strings.Cut(r.Header.Get("Authorization")," ")
    if !ok || !strings.EqualFold(method,"DPoP") || token=="" || len(token)>8192 || strings.ContainsAny(token," \t") ||
        len(r.Header.Values("Authorization"))!=1 || len(r.Header.Values("DPoP"))!=1 || r.URL.RawPath!="" {return empty,unauthorized}
    proof,uri:=r.Header.Get("DPoP"),v.origin+r.URL.EscapedPath()
    thumb,err:=security.CheckResource(proof,r.Method,uri,token)
    if err!=nil{return empty,unauthorized}
    body:=url.Values{"token":{token},"proof":{proof},"method":{r.Method},"uri":{uri}}
    return v.decision(r.Context(),v.authorizeEndpoint,body,scope,thumb)
}
