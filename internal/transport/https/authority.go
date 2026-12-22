package consumerhttp

import (
    "agenux-cli/internal/core"
    "agenux-cli/internal/store"
    "bytes"
    "context"
    "crypto/aes"
    "crypto/cipher"
    "crypto/rand"
    "crypto/sha256"
    "encoding/base64"
    "encoding/hex"
    "encoding/json"
    "io"
    "net"
    "net/http"
    "net/url"
    "os"
    "path/filepath"
    "strings"
    "sync"
    "time"
)

const ticketHeader="Agenux-Internal-Ticket"
const guestHeader="Agenux-Internal-Guest"

// Local, same-account IPC only. The authorization server and its credentials
// are reachable through the Router, never through the public HTTP mux.
type authority struct{
    server *http.Server
    lock *os.File
    auth *verifier
    pending sync.Map
    seal cipher.AEAD
}

type delegation struct{
    target *target
    method,path string
    headers http.Header
    accepted *authorization
    deadline time.Time
}

type exchangeRequest struct{
    Ticket,Target,Method,Path,Scope,Recheck string
}

type exchangeResult struct{
    Decision claims
    Recheck string
}

func authoritySocket(dir string)string{return filepath.Join(dir,"authority.sock")}

func routerTrust(c Config)string{
    hash:=sha256.Sum256([]byte(c.Issuer+"\x00"+c.Audience))
    return hex.EncodeToString(hash[:])
}

// Check an existing trust pin before stopping a live pool. Only the Router
// itself may create a new pin, under its authority lock.
func CheckRouterTrust(dir string,c Config)error{
    var saved string
    err:=store.ReadJSON(filepath.Join(dir,"authority.json"),128,&saved)
    if os.IsNotExist(err){return nil}
    if err!=nil||saved!=routerTrust(c){return core.ErrConfig}
    return nil
}

func(h *router)openAuthority()(*authority,error){
    dir:=h.cfg.Directory
    lock,err:=store.LockPrivateDir(filepath.Join(dir,"authority"));if err!=nil{return nil,err}
    ok:=false
    defer func(){if !ok{lock.Close()}}()
    // Changing the public URL never reassigns old data to a new trust domain.
    h.auth.trust=routerTrust(h.cfg.Config)
    if err=pinRoute(dir,"authority.json",h.auth.trust);err!=nil{return nil,err}
    key:=make([]byte,32)
    if _,err=rand.Read(key);err!=nil{return nil,err}
    block,err:=aes.NewCipher(key);if err!=nil{return nil,err}
    seal,err:=cipher.NewGCM(block);if err!=nil{return nil,err}
    sock:=authoritySocket(dir)
    if st,e:=os.Lstat(sock);e==nil{
        if st.Mode()&os.ModeSocket==0{return nil,core.ErrConfig}
        if err=os.Remove(sock);err!=nil{return nil,err}
    }else if !os.IsNotExist(e){return nil,e}
    ln,err:=net.Listen("unix",sock);if err!=nil{return nil,err}
    if err=os.Chmod(sock,0600);err!=nil{ln.Close();return nil,err}
    a:=&authority{auth:h.auth,lock:lock,seal:seal}
    a.server=&http.Server{Handler:a,ReadHeaderTimeout:2*time.Second,ReadTimeout:3*time.Second,WriteTimeout:3*time.Second,IdleTimeout:30*time.Second,MaxHeaderBytes:4096}
    ok=true
    go a.server.Serve(ln)
    return a,nil
}

func(h *router)ConnState(c net.Conn,state http.ConnState){measuredHandler{}.ConnState(c,state)}

func(h *router)Close(){
    if h.stopReports!=nil{h.stopReports()}
    if h.nodeLock!=nil{h.nodeLock.Close()}
    if h.status!=nil{h.status.Close()}
    h.authority.server.Close()
    h.auth.client.CloseIdleConnections()
    h.authority.lock.Close()
}

// The Router has already checked the proof on a fan-out or creation. For
// SID paths the worker's matched route supplies the scope at redemption.
// Neither the original proof nor the token is sent to a worker.
func(a *authority)issue(t *target,r *http.Request,accepted *authorization,guest bool)string{
    d:=delegation{target:t,method:r.Method,path:r.URL.EscapedPath(),accepted:accepted,deadline:time.Now().Add(5*time.Second)}
    if accepted==nil{
        prefix:=""
        if guest{prefix="Anonymous-"}
        d.headers=http.Header{"Authorization":r.Header.Values(prefix+"Authorization"),"Dpop":r.Header.Values(prefix+"DPoP")}
    }
    var buf [32]byte
    if _,err:=rand.Read(buf[:]);err!=nil{return ""}
    ticket:=base64.RawURLEncoding.EncodeToString(buf[:])
    a.pending.Store(ticket,d)
    return ticket
}

func(h *router)forward(w http.ResponseWriter,r *http.Request,t *target,accepted *authorization){
    req:=r.WithContext(r.Context())
    req.Header=make(http.Header)
    for _,name:=range []string{"Content-Type","Content-Encoding","X-Content-SHA256","Idempotency-Key","Last-Event-ID","Agenux-Tools","Agenux-Tool-Binding","Agenux-Tool-Message"}{
        for _,v:=range r.Header.Values(name){req.Header.Add(name,v)}
    }
    ticket:=h.authority.issue(t,r,accepted,false)
    defer h.authority.pending.Delete(ticket)
    req.Header.Set(ticketHeader,ticket)
    if r.Method=="POST"&&strings.HasSuffix(r.URL.Path,"/claim")&&strings.Count(r.URL.Path,"/")==4{
        guest:=h.authority.issue(t,r,nil,true)
        defer h.authority.pending.Delete(guest)
        req.Header.Set(guestHeader,guest)
    }
    t.proxy.ServeHTTP(w,req)
}

func(a *authority)redeem(ctx context.Context,q exchangeRequest)(authorization,error){
    var empty authorization
    raw,ok:=a.pending.LoadAndDelete(q.Ticket)
    if !ok{return empty,unauthorized}
    d:=raw.(delegation)
    if d.target.key!=q.Target||q.Method!=d.method||q.Path!=d.path||!time.Now().Before(d.deadline){return empty,unauthorized}
    ctx,cancel:=context.WithDeadline(ctx,d.deadline);defer cancel()
    var grant authorization
    if d.accepted!=nil{
        if d.accepted.scope!=q.Scope{return empty,forbidden}
        // Tags can narrow while the Router probes readiness or fans out.
        // Check this destination against the fresh decision, not the old list.
        var err error
        grant,err=a.auth.inspect(ctx,d.accepted.token,q.Scope)
        if err!=nil{return empty,err}
        if !d.accepted.matches(grant){return empty,forbidden}
    }else{
        req,err:=http.NewRequestWithContext(ctx,q.Method,d.path,nil)
        if err!=nil{return empty,unauthorized}
        req.Header=d.headers
        grant,err=a.auth.authorize(req,q.Scope)
        if err!=nil{return empty,err}
    }
    if !grant.permits(d.target.tags){return empty,forbidden}
    return grant,nil
}

// Rechecks do not confer permission to start another request. Keep only a
// sealed reference with the worker, bound to this boot, target and action.
func(a *authority)resolve(ctx context.Context,q exchangeRequest)(exchangeResult,error){
    var out exchangeResult
    if q.Target==""||q.Scope==""||(q.Ticket=="")==(q.Recheck==""){return out,unauthorized}
    aad:=[]byte(q.Target+"\x00"+q.Scope)
    n:=a.seal.NonceSize()
    if q.Recheck!=""{
        data,err:=base64.RawURLEncoding.DecodeString(q.Recheck)
        if err!=nil||len(data)<=n{return out,unauthorized}
        token,err:=a.seal.Open(nil,data[:n],data[n:],aad)
        if err!=nil{return out,unauthorized}
        grant,err:=a.auth.inspect(ctx,string(token),q.Scope)
        if err!=nil{return out,err}
        return exchangeResult{grant.decision,q.Recheck},nil
    }
    grant,err:=a.redeem(ctx,q);if err!=nil{return out,err}
    nonce:=make([]byte,n)
    if _,err=rand.Read(nonce);err!=nil{return out,unavailable}
    data:=a.seal.Seal(nonce,nonce,[]byte(grant.token),aad)
    return exchangeResult{grant.decision,base64.RawURLEncoding.EncodeToString(data)},nil
}

func(a *authority)ServeHTTP(w http.ResponseWriter,r *http.Request){
    w.Header().Set("Cache-Control","no-store")
    if r.Method!="POST"{w.WriteHeader(404);return}
    r.Body=http.MaxBytesReader(w,r.Body,16384)
    switch r.URL.Path{
    case "/exchange":
        var q exchangeRequest
        if !parse(r,&q){w.WriteHeader(400);return}
        result,err:=a.resolve(r.Context(),q)
        if err!=nil{authError(w,err);return}
        reply(w,200,result)
    case "/internal/v1/authorization-events":
        if !a.auth.cfg.AuthorizationEvents||r.ParseForm()!=nil{w.WriteHeader(503);return}
        form:=url.Values{}
        for _,k:=range []string{"epoch","cursor"}{if v:=r.PostForm.Get(k);v!=""{form.Set(k,v)}}
        e:=a.auth.fetchEvent(r.Context(),form)
        if e==nil{w.WriteHeader(503);return}
        reply(w,200,e)
    default:w.WriteHeader(404)
    }
}

func workerVerifier(c Config,tags serviceTags,instance core.Instance)*verifier{
    transport:=&http.Transport{MaxIdleConnsPerHost:16,IdleConnTimeout:time.Minute,DialContext:func(ctx context.Context,_,_ string)(net.Conn,error){
        return (&net.Dialer{}).DialContext(ctx,"unix",authoritySocket(c.Route.Directory))
    }}
    client:=http.Client{Timeout:2*time.Second,Transport:transport,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
    return &verifier{cfg:c,instance:instance,tags:tags,pool:PoolIdentity(c.Route.Directory),client:client,
        endpoint:"http://localhost/exchange",authorizeEndpoint:"http://localhost/internal/v1/authorize"}
}

func(v *verifier)exchange(ctx context.Context,q exchangeRequest)(authorization,error){
    var empty authorization
    q.Target=v.target
    data,err:=json.Marshal(q);if err!=nil{return empty,unavailable}
    req,err:=http.NewRequestWithContext(ctx,"POST",v.endpoint,bytes.NewReader(data));if err!=nil{return empty,unavailable}
    resp,err:=v.client.Do(req);if err!=nil{return empty,unavailable}
    defer resp.Body.Close()
    switch resp.StatusCode{
    case 401:return empty,unauthorized
    case 403:return empty,forbidden
    case 200:
    default:return empty,unavailable
    }
    raw,err:=io.ReadAll(io.LimitReader(resp.Body,65537))
    var result exchangeResult
    if err!=nil||len(raw)>65536||json.Unmarshal(raw,&result)!=nil||result.Recheck==""{return empty,unavailable}
    c:=result.Decision
    if c.Aud!=v.pool||len(c.Iss)!=64||c.RejectedSelector!=nil||!c.Tags.valid(){return empty,forbidden}
    return v.bind(c,result.Recheck,q.Scope)
}
