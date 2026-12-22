package consumerhttp

import (
    "agenux-cli/internal/core"
    "context"
    "crypto/ecdsa"
    "crypto/elliptic"
    "crypto/rand"
    "crypto/sha256"
    "encoding/base64"
    "encoding/json"
    "net"
    "net/http"
    "net/http/httptest"
    "os"
    "path/filepath"
    "strings"
    "sync/atomic"
    "testing"
    "time"
)

func TestRouteCapabilityIntersection(t *testing.T){
    a:=core.Capabilities{AppContext:true,ClientTools:true,Upload:true,Media:[]string{"a","b","c"},Modes:map[string]string{"a":"x","b":"y","c":"z"},MaxFiles:8}
    b:=core.Capabilities{AppContext:true,Upload:true,Media:[]string{"a","b"},Modes:map[string]string{"a":"x","b":"z"},MaxFiles:4}
    intersect(&a,b)
    if !a.AppContext||a.ClientTools||!a.Upload||a.MaxFiles!=4||len(a.Media)!=1||a.Media[0]!="a"||len(a.Modes)!=1{t.Fatal("overstated common capabilities")}
    intersect(&a,core.Capabilities{})
    if a.AppContext||a.Upload||len(a.Media)!=0||len(a.Modes)!=0{t.Fatal("no shared format")}
}

func TestRouteBudget(t *testing.T){
    a:=Allocation{MaxConcurrent:3,WarmWorkers:1,MemoryMiB:256,RPM:50,TPM:5000}
    b:=a
    cap:=Allocation{MaxConcurrent:6,WarmWorkers:2,MemoryMiB:512,RPM:100,TPM:10000}
    cfg:=RouterConfig{NodeBudget:&cap,Services:[]Registration{{Allocation:&a},{Draining:true,Allocation:&b}}}
    if !cfg.withinBudget(){t.Fatal("exact budget rejected")}
    for _,alter:=range []func(){func(){b.MaxConcurrent++},func(){b.WarmWorkers++},func(){b.MemoryMiB++},func(){b.RPM++},func(){b.TPM++},func(){b.RPM=0},func(){b.TPM=-1}}{
        b=a
        alter()
        if cfg.withinBudget()||a.socketKey("binding")==b.socketKey("binding"){t.Fatal("accepted allocation mismatch")}
    }
}

func TestRouteBindings(t *testing.T){
    dir:=t.TempDir()
    if err:=os.Chmod(dir,0700);err!=nil{t.Fatal(err)}
    a:=routeBinding{ID:"first",StateDir:dir}
    b:=a;b.InstanceID="replacement"
    id:=strings.Repeat("z",32)
    if a.publish(dir,id)!=nil||a.publish(dir,id)!=nil||b.publish(dir,id)==nil||a.publish(dir,id)!=nil{t.Fatal("route collision")}
    if pinState(dir,a.key())!=nil||pinState(dir,b.key())==nil{t.Fatal("state reused by replacement")}
}

func TestRoutedAuthorization(t *testing.T){
    // Keep Unix socket names short even on hosts with long test directories.
    dir,err:=os.MkdirTemp("/tmp","r-");if err!=nil{t.Fatal(err)}
    defer os.RemoveAll(dir)
    dir,err=filepath.EvalSymlinks(dir);if err!=nil{t.Fatal(err)}
    key,err:=ecdsa.GenerateKey(elliptic.P256(),rand.Reader);if err!=nil{t.Fatal(err)}
    enc:=base64.RawURLEncoding.EncodeToString
    digest:=func(data []byte)string{h:=sha256.Sum256(data);return enc(h[:])}
    jwk:=map[string]string{"kty":"EC","crv":"P-256","x":enc(key.X.FillBytes(make([]byte,32))),"y":enc(key.Y.FillBytes(make([]byte,32)))}
    pub,_:=json.Marshal(jwk)
    header,_:=json.Marshal(map[string]any{"alg":"ES256","typ":"dpop+jwt","jwk":jwk})
    authSocket:=filepath.Join(dir,"auth")
    ln,err:=net.Listen("unix",authSocket);if err!=nil{t.Fatal(err)}
    var allow atomic.Bool
    var proofs atomic.Int64
    allow.Store(true)
    exp:=time.Now().Unix()+300
    auth:=&http.Server{Handler:http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        c:=claims{Tools:grantedTools{},Active:true,Iss:"https://issuer.test",Aud:"resource",Sub:r.FormValue("token"),Client:"app",Tenant:"t",App:"app",Grant:"grant",TokenType:"DPoP",Scope:"session:create session:read chat:send",Exp:exp}
        c.Client=digest([]byte("client"))
        c.Tags=serviceTags{"unrelated"}
        if allow.Load(){c.Tags=append(c.Tags,"coding")}
        switch c.Sub{
        case "untagged":c.Tags=nil
        case "empty":c.Tags=serviceTags{}
        case "mixed":c.RejectedSelector=json.RawMessage(`["pi-fast"]`)
        case "id-only":c.Tags=nil;c.RejectedSelector=json.RawMessage(`["pi-fast"]`)
        }
        c.Cnf.JKT=digest(pub)
        if r.URL.Path=="/internal/v1/authorize"{
            proofs.Add(1)
            c.ProofHash=digest([]byte(r.FormValue("proof")))
        }
        json.NewEncoder(w).Encode(c)
    })}
    go auth.Serve(ln)
    defer auth.Close()
    origin:="https://example.test"
    cfg:=Config{Audience:"resource",Issuer:"https://issuer.test",Secret:strings.Repeat("x",32),IntrospectionSocket:authSocket}
    root:=filepath.Join(dir,"state")
    broker:=&testCLIBroker{root:root,audience:PoolIdentity(dir)}
    svc,err:=core.OpenTextService(PoolIdentity(dir),root,broker,core.Limits{HTTPSSlotMode:core.SlotMultiplexed});if err!=nil{t.Fatal(err)}
    defer svc.Close()
    _,uuid,kind:=broker.Binding()
    reg:=Registration{ID:"pi-fast",StateDir:root,AgentType:kind,InstanceID:uuid}
    reg.Tags="tools, Coding"
    rc:=RouterConfig{Config:cfg,Directory:dir,Services:[]Registration{reg},Default:reg.ID}
    bad:=rc;bad.Applications=map[string]Application{}
    if _,err=NewRouter(bad,origin);err==nil{t.Fatal("router accepted local application policy")}
    bad=rc;bad.Services=[]Registration{reg,reg}
    if _,err=NewRouter(bad,origin);err==nil{t.Fatal("allowed duplicate")}
    untagged:=reg;untagged.Tags=""
    bad.Services=[]Registration{untagged}
    if _,err=NewRouter(bad,origin);err==nil{t.Fatal("untagged service accepted")}
    other:=reg;other.ID="other"
    other.Tags="not-coding"
    bad.Services=[]Registration{reg,other}
    if _,err=NewRouter(bad,origin);err==nil{t.Fatal("allowed shared state")}
    other.StateDir=root+"2"
    rc.Services=append(rc.Services,other)
    rc.AgentStatusSocket=filepath.Join(dir,"status.sock")
    h,err:=NewRouter(rc,origin);if err!=nil{t.Fatal(err)}
    defer func(){if h!=nil{h.Close()}}()
    if _,e:=NewRouter(rc,origin);e==nil{t.Fatal("two authorities in one directory")}
    cfg=Config{Route:&ServiceRoute{ID:reg.ID,Directory:dir,Tags:reg.Tags}}
    b:=routeBinding{reg.ID,uuid,kind,root,PoolIdentity(dir)}
    if err=svc.PrepareRoutes(func(id string)error{return b.publish(dir,id)});err!=nil{t.Fatal(err)}
    handler,err:=consumerHandler(cfg,"",svc);if err!=nil{t.Fatal(err)}
    tags,err:=parseServiceTags(reg.Tags);if err!=nil{t.Fatal(err)}
    listener,err:=net.Listen("unix",socketName(dir,tags.socketKey(b.key())));if err!=nil{t.Fatal(err)}
    backend:=&http.Server{Handler:handler}
    go backend.Serve(listener)
    defer backend.Close()
    request:=func(method,path,token,body,k string,want int)string{
        t.Helper()
        req:=httptest.NewRequest(method,path,strings.NewReader(body))
        payload,_:=json.Marshal(map[string]any{"jti":randomID(),"iat":time.Now().Unix(),"htm":method,"htu":origin+path,"ath":digest([]byte(token))})
        text:=enc(header)+"."+enc(payload);sum:=sha256.Sum256([]byte(text))
        r,s,e:=ecdsa.Sign(rand.Reader,key,sum[:]);if e!=nil{t.Fatal(e)}
        req.Header.Set("DPoP",text+"."+enc(append(r.FillBytes(make([]byte,32)),s.FillBytes(make([]byte,32))...)))
        req.Header.Set("Authorization","DPoP "+token)
        if k!=""{req.Header.Set("Idempotency-Key",k)}
        before:=proofs.Load()
        out:=httptest.NewRecorder();h.ServeHTTP(out,req)
        if out.Code!=want{t.Fatalf("%s status %d, want %d",path,out.Code,want)}
        if (want==200||want==201||want==202)&&proofs.Load()-before!=1{t.Fatal("expected exactly one reservation")}
        if proofs.Load()-before>1{t.Fatal("proof consumed twice")}
        return out.Body.String()
    }
    request("POST",statusPath,"alice","{}","",404)
    request("GET","/v1/agents","alice","","",404)
    readStatus:=func()[]agentReport{
        t.Helper()
        transport:=&http.Transport{DisableKeepAlives:true,DialContext:func(ctx context.Context,_,_ string)(net.Conn,error){
            return (&net.Dialer{}).DialContext(ctx,"unix",rc.AgentStatusSocket)
        }}
        req,_:=http.NewRequest("POST","http://localhost"+statusPath,strings.NewReader(`{"Refs":["`+digest([]byte("grant"))+`"]}`))
        resp,e:=transport.RoundTrip(req);if e!=nil{t.Fatal(e)}
        defer resp.Body.Close()
        var data struct{Issuer,Audience string;Agents []agentReport}
        if resp.StatusCode!=200||json.NewDecoder(resp.Body).Decode(&data)!=nil||data.Issuer!=rc.Issuer||data.Audience!="resource"||len(data.Agents)!=2{t.Fatal("agent response",resp.StatusCode)}
        if data.Agents[0].Status==nil||data.Agents[0].Status.Instance!="pi-main"||data.Agents[1].Status!=nil{t.Fatal("partial pool response")}
        return data.Agents
    }
    if reports:=readStatus();len(reports[0].Status.Used)!=0||reports[0].Tags[0]!="coding"{t.Fatal("unexpected usage")}
    request("GET","/v1/agents/pi-fast/capabilities","alice","","",404)
    request("GET","/v1/agents/pi-fast/sessions","alice","","",404)
    request("GET","/internal/v1/sessions","alice","","",404)
    for _,token:=range []string{"untagged","empty","mixed","id-only"}{
        request("POST","/v1/sessions",token,"{}","",403)
        request("GET","/v1/capabilities",token,"","",403)
    }
    caps:=request("GET","/v1/capabilities","alice","","",200)
    if strings.Contains(caps,"pi-fast")||strings.Contains(caps,"suspend_on_tool_wait")||strings.Contains(caps,"coding"){t.Fatal("backend details disclosed")}
    request("POST","/v1/sessions","alice",`{"tags":"coding"}`,"",400)
    request("POST","/v1/sessions","alice",`{"agent_tags":["coding"]}`,"",400)
    for _,input:=range []string{`null`,`[]`,`{"agent_id":null}`,`{"agent_id":"pi-fast"}`,`{"agent_id":"other"}`,`{"Agent_ID":"other"}`,`{}{}`,`{"worker":1}`}{
        request("POST","/v1/sessions","alice",input,"",400)
    }
    create:=func()string{return request("POST","/v1/sessions","alice","{}","key",201)}
    first:=create()
    if strings.Contains(first,"agent")||first!=create(){t.Fatal("idempotent create changed")}
    var session struct{ID string}
    if json.Unmarshal([]byte(first),&session)!=nil||!validID.MatchString(session.ID){t.Fatal("session id")}
    path:="/v1/sessions/"+session.ID+"/messages"
    request("POST",path,"bob",`{"text":"first"}`,"one",404)
    if strings.Contains(request("GET","/v1/sessions","bob","","",200),session.ID){t.Fatal("cross-user listing")}
    rc.Default="other"
    rc.Services[0].Draining=true
    h.Close()
    changed:=rc
    changed.Issuer="https://other.test"
    if _,e:=NewRouter(changed,origin);e==nil{t.Fatal("issuer takeover")}
    changed=rc
    changed.Audience="other"
    if _,e:=NewRouter(changed,origin);e==nil{t.Fatal("audience takeover")}
    old:=origin
    origin="https://second.test"
    h,err=NewRouter(rc,origin);if err!=nil{t.Fatal(err)}
    origin,old=old,origin
    request("GET","/v1/sessions","alice","","",401)
    origin=old
    if first!=create(){t.Fatal("creation key moved after default change and drain")}
    request("POST","/v1/sessions","alice",`{"agent_id":"other"}`,"",400)
    request("POST","/v1/sessions","alice","{}","",503)
    if !strings.Contains(request("GET","/v1/sessions","alice","","",200),session.ID){t.Fatal("lost draining session")}
    request("POST",path,"alice",`{"text":"first"}`,"one",202)
    deadline:=time.Now().Add(4*time.Second)
    for{
        reports:=readStatus()
        if reports[0].Draining&&len(reports[0].Status.Used)==1{break}
        if time.Now().After(deadline){t.Fatal("draining agent missing execution record")}
        time.Sleep(20*time.Millisecond)
    }
    v,err:=newVerifier(cfg,"",svc.Instance());if err!=nil{t.Fatal(err)}
    target:=h.byID[reg.ID]
    v.target=target.key
    grant,err:=h.auth.inspect(context.Background(),"alice","session:read");if err!=nil{t.Fatal(err)}
    req:=httptest.NewRequest("GET","/v1/sessions",nil)
    ticket:=h.authority.issue(target,req,&grant,false)
    req.Header.Set(ticketHeader,ticket)
    a,err:=v.authorize(req,"session:read");if err!=nil||a.token=="alice"{t.Fatal("private delegation",err)}
    if _,err=v.authorize(req,"session:read");err!=unauthorized{t.Fatal("ticket replay")}
    if !v.current(context.Background(),a){t.Fatal("private recheck failed")}
    if _,e:=v.inspect(context.Background(),a.token,"chat:send");e!=unauthorized{t.Fatal("recheck changed action")}
    if _,e:=v.inspect(context.Background(),"alice","session:read");e!=unauthorized{t.Fatal("raw credential accepted")}
    for _,bad:=range []string{"method","path","target","expired","scope"}{
        ticket=h.authority.issue(target,req,&grant,false)
        q:=exchangeRequest{Ticket:ticket,Target:target.key,Method:req.Method,Path:req.URL.Path,Scope:"session:read"}
        switch bad{
        case "method":q.Method="POST"
        case "path":q.Path="/v1/capabilities"
        case "target":q.Target=h.byID["other"].key
        case "scope":q.Scope="chat:send"
        case "expired":
            raw,_:=h.authority.pending.Load(ticket)
            d:=raw.(delegation)
            d.deadline=time.Now().Add(-time.Second)
            h.authority.pending.Store(ticket,d)
        }
        if _,e:=h.authority.resolve(context.Background(),q);e==nil{t.Fatal("bad delegation accepted",bad)}
    }
    forged:=httptest.NewRequest("GET","/v1/sessions/"+session.ID+"/events",nil)
    forged.Header.Set(ticketHeader,h.authority.issue(target,forged,&grant,false))
    forged.Header.Set("X-Forwarded-Host","second.test")
    denied:=httptest.NewRecorder()
    h.ServeHTTP(denied,forged)
    if denied.Code!=401{t.Fatal("external ticket bypass",denied.Code)}
    h.authority.pending.Delete(forged.Header.Get(ticketHeader))
    ticket=h.authority.issue(target,req,&grant,false)
    req.Header.Set(ticketHeader,ticket)
    allow.Store(false)
    if _,e:=v.authorize(req,"session:read");e!=forbidden{t.Fatal("stale assignment accepted",e)}
    if v.current(context.Background(),a){t.Fatal("removed agent still authorized")}
    request("POST","/v1/sessions","alice","{}","key",403)
    request("POST","/v1/sessions","alice","{}","",403)
    request("GET","/v1/capabilities","alice","","",403)
    request("GET","/v1/sessions","alice","","",403)
    request("GET","/v1/sessions/"+session.ID+"/events","alice","","",403)
}
