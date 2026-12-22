package consumerhttp

import (
    "agenux-cli/internal/core"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/store"
    "bytes"
    "context"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "fmt"
    "io"
    "regexp"
    "sync/atomic"
    "net"
    "net/http"
    "net/http/httputil"
    "os"
    "path/filepath"
    "slices"
    "strings"
    "time"
)

type RouterConfig struct{
    Config
    Directory,Default string
    Services []Registration
    NodeBudget *Allocation
}

type Registration struct{
    ID,Name,AgentType,InstanceID,StateDir string
    Tags string
    Draining bool
    Allocation *Allocation
}

type target struct{
    key string
    Registration
    tags serviceTags
    transport *http.Transport
    proxy *httputil.ReverseProxy
}

type router struct{
    cfg RouterConfig
    auth *verifier
    byID,byKey map[string]*target
    next atomic.Uint64
    authority *authority
    status *http.Server
    stopReports func()
    nodeLock *os.File
}

func NewRouter(cfg RouterConfig,origin string)(*router,error){
    if cfg.Route!=nil||!privateDirectory(cfg.Directory)||len(cfg.Services)==0||len(cfg.Services)>64{return nil,core.ErrConfig}
    if !cfg.withinBudget(){return nil,core.ErrConfig}
    cfg.tagPool=true
    h:=&router{cfg:cfg,byID:map[string]*target{},byKey:map[string]*target{}}
    roots:=map[string]bool{}
    for _,s:=range cfg.Services{
        tags,err:=parseServiceTags(s.Tags);if err!=nil{return nil,err}
        if !logicalID.MatchString(s.ID)||s.Name!=""&&strings.TrimSpace(s.Name)==""||len(s.Name)>128||!identity.ValidPrincipalID(s.InstanceID)||
            h.byID[s.ID]!=nil||!filepath.IsAbs(s.StateDir)||filepath.Clean(s.StateDir)!=s.StateDir||s.StateDir=="/"||s.StateDir==cfg.Directory||roots[s.StateDir]{return nil,core.ErrConfig}
        roots[s.StateDir]=true
        instance,err:=core.ResolveInstance(identity.Consumer,PoolIdentity(cfg.Directory),s.AgentType);if err!=nil{return nil,err}
        if s.ID==cfg.Default{
            h.auth,err=newVerifier(cfg.Config,origin,instance);if err!=nil{return nil,err}
            h.auth.pool=PoolIdentity(cfg.Directory)
        }
        binding:=routeBinding{s.ID,s.InstanceID,s.AgentType,s.StateDir,PoolIdentity(cfg.Directory)}
        key:=binding.key()
        var pinned string
        if err=store.ReadJSON(filepath.Join(cfg.Directory,"agent-"+s.ID),128,&pinned);!os.IsNotExist(err)&&(err!=nil||pinned!=key){return nil,core.ErrConfig}
        endpoint:=tags.socketKey(s.Allocation.socketKey(key))
        sock:=socketName(cfg.Directory,endpoint)
        if len(sock)>103{return nil,core.ErrConfig}
        t:=&target{Registration:s,tags:tags,key:endpoint}
        dialer:=net.Dialer{Timeout:time.Second}
        t.transport=&http.Transport{DialContext:func(ctx context.Context,_,_ string)(net.Conn,error){
            return dialer.DialContext(ctx,"unix",sock)
        },DisableKeepAlives:true,DisableCompression:true,ResponseHeaderTimeout:45*time.Second}
        t.proxy=&httputil.ReverseProxy{Transport:t.transport,Rewrite:func(p *httputil.ProxyRequest){
            p.Out.URL.Scheme="http"
            p.Out.URL.Host="localhost"
            p.Out.Host="localhost"
        },ErrorHandler:func(w http.ResponseWriter,_ *http.Request,_ error){w.WriteHeader(503)}}
        h.byID[s.ID]=t
        h.byKey[key]=t
    }
    if h.auth==nil{return nil,core.ErrConfig}
    authority,err:=h.openAuthority();if err!=nil{return nil,err}
    h.authority=authority
    h.status,err=openStatus(cfg.Config,h.agentReports)
    if err!=nil{h.Close();return nil,err}
    if cfg.NodeID!=""{
        cache,e:=os.UserCacheDir();if e!=nil{h.Close();return nil,e}
        h.nodeLock,err=store.LockPrivateDir(filepath.Join(cache,"agenux","nodes",cfg.NodeID))
        if err!=nil{h.Close();return nil,fmt.Errorf("cannot lock node, check for another running Router: %w",err)}
        h.stopReports=h.auth.startReports(h.agentReports,10*time.Second)
    }
    return h,nil
}

func(t *target)ready(ctx context.Context)bool{
    if t.Draining{return false}
    ctx,cancel:=context.WithTimeout(ctx,time.Second);defer cancel()
    req,_:=http.NewRequestWithContext(ctx,"GET","http://localhost/internal/ready",nil)
    resp,err:=t.transport.RoundTrip(req)
    if err!=nil{return false}
    resp.Body.Close()
    return resp.StatusCode==204
}

var idempotencyKey=regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9._-]{0,127}$`)

func createKey(r *http.Request)(string,bool){
    keys:=r.Header.Values("Idempotency-Key")
    if len(keys)==0{return "",true}
    return keys[0],len(keys)==1&&idempotencyKey.MatchString(keys[0])
}

func creationName(owner,key string)string{
    sum:=sha256.Sum256([]byte(owner+"\x00"+key))
    return "create-"+hex.EncodeToString(sum[:])
}

func authError(w http.ResponseWriter,err error){
    switch err{
    case unauthorized:w.Header().Set("WWW-Authenticate","DPoP");w.WriteHeader(401)
    case forbidden:w.WriteHeader(403)
    default:w.WriteHeader(503)
    }
}

// A new session is the only point at which the pool can select a worker.
// Never retry a forwarded POST, even if its response was lost.
func(h *router)create(w http.ResponseWriter,r *http.Request){
    key,ok:=createKey(r)
    if !ok{w.WriteHeader(400);return}
    a,err:=h.auth.authorize(r,"session:create")
    if err!=nil{authError(w,err);return}
    // Reject selectors before they can advance the pool's rotation.
    raw,err:=io.ReadAll(http.MaxBytesReader(w,r.Body,70000))
    var body map[string]json.RawMessage
    if err!=nil||json.Unmarshal(raw,&body)!=nil||body==nil||len(body)!=0{w.WriteHeader(400);return}
    r.Body=io.NopCloser(bytes.NewReader(raw))
    if key!=""{
        var route string
        err=store.ReadJSON(filepath.Join(h.cfg.Directory,creationName(a.owner,key)),128,&route)
        if !os.IsNotExist(err){
            t:=h.byKey[route]
            if err!=nil||t==nil{w.WriteHeader(503);return}
            if !a.permits(t.tags){w.WriteHeader(403);return}
            h.forward(w,r,t,&a)
            return
        }
    }
    candidates:=h.allowed(a)
    if len(candidates)==0{w.WriteHeader(403);return}
    candidates=slices.DeleteFunc(candidates,func(t *target)bool{return t.Draining})
    if len(candidates)==0{w.WriteHeader(503);return}
    start:=int((h.next.Add(1)-1)%uint64(len(candidates)))
    ctx,cancel:=context.WithTimeout(r.Context(),3*time.Second);defer cancel()
    for i:=range candidates{
        t:=candidates[(start+i)%len(candidates)]
        if t.ready(ctx){
            h.forward(w,r,t,&a)
            return
        }
    }
    w.WriteHeader(503)
}

func(h *router)allowed(a authorization)[]*target{
    var pool []*target
    for _,s:=range h.cfg.Services{
        if !a.permits(h.byID[s.ID].tags){continue}
        if s.ID==h.cfg.Default{pool=append([]*target{h.byID[s.ID]},pool...)}else{pool=append(pool,h.byID[s.ID])}
    }
    return pool
}

func(h *router)ServeHTTP(w http.ResponseWriter,r *http.Request){
    w.Header().Set("Cache-Control","no-store")
    path:=r.URL.Path
    if r.Header.Get("Connection")!=""{
        for _,line:=range r.Header.Values("Connection"){
            for _,part:=range strings.Split(line,","){
                if strings.EqualFold(strings.TrimSpace(part),"Idempotency-Key"){w.WriteHeader(400);return}
            }
        }
    }
    if r.URL.RawPath!=""||r.URL.IsAbs()||r.Header.Get("Upgrade")!=""||strings.Contains(path,"//")||strings.Contains(path,"/."){
        w.WriteHeader(400);return
    }
    var dest *target
    switch{
    case (path=="/v1/capabilities"||path=="/v1/sessions")&&r.Method=="GET":
        h.aggregate(w,r);return
    case path=="/v1/sessions"&&r.Method=="POST":
        h.create(w,r);return
    case strings.HasPrefix(path,"/v1/sessions/"):
        sid,_,_:=strings.Cut(strings.TrimPrefix(path,"/v1/sessions/"),"/")
        if validID.MatchString(sid){
            var key string
            err:=store.ReadJSON(filepath.Join(h.cfg.Directory,"session-"+sid),128,&key)
            if !os.IsNotExist(err){
                if err!=nil||h.byKey[key]==nil{w.WriteHeader(503);return}
                dest=h.byKey[key]
            }
        }
    }
    if dest==nil{w.WriteHeader(404);return}
    h.forward(w,r,dest,nil)
}
