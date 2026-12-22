package main

import (
    consumerhttp "agenux-cli/internal/transport/https"
    "context"
    "encoding/base64"
    "encoding/json"
    "errors"
    "fmt"
    "net"
    "net/http"
    "os"
    "os/exec"
    "path/filepath"
    "strings"
    "testing"
)

func lifecycleFixture(t *testing.T,name,port string)(string,consumerhttp.Config){
    t.Helper()
    dir:=t.TempDir()
    path:=filepath.Join(dir,"resource.json")
    if err:=writeTemplate(path,poolExample);err!=nil{t.Fatal(err)}
    f,err:=lockGateway(path,true,false);if err!=nil{t.Fatal(err)}
    defer f.lock.Close()
    f.g.Listen="127.0.0.1:"+port
    token:=func(value string)string{return base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat(value,32)))}
    c:=consumerhttp.Config{NodeID:token(name),Secret:token(strings.ToUpper(name)),Issuer:"https://issuer",Audience:"test",
        IntrospectionURL:"https://private/nodes/v1/oauth/introspect",ConsoleTenants:[]string{"tenant"},AuthorizationEvents:true}
    if err=f.install("https://origin",c);err!=nil{t.Fatal(err)}
    return path,c
}

func lifecycleRun(t *testing.T,path,action,from string,api nodeAPI)error{
    t.Helper()
    in,w,err:=os.Pipe();if err!=nil{t.Fatal(err)}
    defer in.Close()
    w.WriteString(strings.Repeat("A",43)+"\n");w.Close()
    out,err:=os.OpenFile(os.DevNull,os.O_WRONLY,0);if err!=nil{t.Fatal(err)}
    defer out.Close()
    opt:=lifecycleOptions{action:action,path:path,from:from,stdin:true}
    return runLifecycle(opt,poolUnit{path:path},in,out,api)
}

func TestGatewayLockAllowsRouterStatusSocket(t *testing.T){
    tmp,err:=os.MkdirTemp("/tmp","gw-");if err!=nil{t.Fatal(err)}
    defer os.RemoveAll(tmp)
    dir,err:=filepath.EvalSymlinks(tmp);if err!=nil{t.Fatal(err)}
    t.Setenv("HOME",dir);t.Setenv("XDG_CACHE_HOME",dir)
    resource:=filepath.Join(dir,"resource.json")
    if err=writeTemplate(resource,poolExample);err!=nil{t.Fatal(err)}
    f,err:=lockGateway(resource,true,false);if err!=nil{t.Fatal(err)}
    defer f.lock.Close()
    f.g.AgentStatusSocket=filepath.Join(dir,"status.sock")
    c:=consumerhttp.Config{NodeID:strings.Repeat("A",43),Secret:strings.Repeat("B",42)+"A",
        Issuer:"https://issuer.test",Audience:"resource",IntrospectionURL:"https://127.0.0.1:1/nodes/v1/oauth/introspect"}
    if err=f.install("https://gateway.test",c);err!=nil{t.Fatal(err)}
    p,err:=readPool(resource);if err!=nil{t.Fatal(err)}
    routes:=filepath.Join(dir,"routes")
    if err=os.Mkdir(routes,0700);err!=nil{t.Fatal(err)}
    reg:=consumerhttp.Registration{ID:"pi-main",InstanceID:"1440ccba-26d1-4be1-891f-ef9849f54519",AgentType:"pi",Tags:"tools",StateDir:p.StateDir}
    router,err:=consumerhttp.NewRouter(consumerhttp.RouterConfig{Config:p.Config,Directory:routes,Default:reg.ID,Services:[]consumerhttp.Registration{reg}},p.Origin)
    if err!=nil{t.Fatal(err)}
    defer router.Close()
    tr:=&http.Transport{DisableKeepAlives:true,DialContext:func(ctx context.Context,_,_ string)(net.Conn,error){
        return (&net.Dialer{}).DialContext(ctx,"unix",f.g.AgentStatusSocket)
    }}
    req,_:=http.NewRequest("POST","http://localhost/internal/v1/agents",strings.NewReader("{}"))
    resp,err:=tr.RoundTrip(req);if err!=nil{t.Fatal(err)}
    defer resp.Body.Close()
    var status struct{NodeID string}
    if resp.StatusCode!=200||json.NewDecoder(resp.Body).Decode(&status)!=nil||status.NodeID!=c.NodeID{t.Fatal("missing bound socket status")}
    if other,e:=lockGateway(resource,true,false);e==nil{other.lock.Close();t.Fatal("parallel gateway change allowed")}
    f.lock.Close()
    other,err:=lockGateway(resource,true,false);if err!=nil{t.Fatal(err)}
    other.lock.Close()
}

func TestGatewayLockRejectsSymlink(t *testing.T){
    dir:=t.TempDir()
    if err:=os.Symlink(t.TempDir(),filepath.Join(dir,".gateway.lock"));err!=nil{t.Fatal(err)}
    if f,err:=lockGateway(filepath.Join(dir,"resource.json"),true,false);err==nil{f.lock.Close();t.Fatal("followed symlink")}
}

func TestOfflineRotation(t *testing.T){
    for _,mode:=range []string{"ok","lost-commit","verification-failure","conflict","unknown"}{
        t.Run(mode,func(t *testing.T){
            path,old:=lifecycleFixture(t,"a","10001")
            var candidate string
            var committed,cancelled bool
            api:=nodeAPI{call:func(c consumerhttp.Config,action,key string)(consumerhttp.NodeState,error){
                state,_:=fixtureNodeAction(c,action,key)
                state.ConsoleTenants=[]string{"updated"}
                switch action{
                case "refresh":
                    if c.Secret!=old.Secret||key==old.Secret||len(key)!=43{t.Fatal("wrong refresh credential")}
                    if mode=="conflict"{return state,consumerhttp.ErrNodeConflict}
                    candidate=key;state.Pending=true
                case "status":
                    if c.Secret==candidate{
                        if mode=="verification-failure"{return state,consumerhttp.ErrNodeUnauthorized}
                        if committed&&mode=="unknown"{return state,consumerhttp.ErrNodeUncertain}
                        state.Pending=!committed
                    }
                case "commit":
                    if c.Secret!=candidate{t.Fatal("committed with old credential")}
                    committed=true
                    if mode!="ok"{return state,consumerhttp.ErrNodeUncertain}
                case "cancel":
                    if c.Secret!=old.Secret||key!=candidate{t.Fatal("cancelled another candidate")}
                    cancelled=true
                default:t.Fatal(action)
                }
                return state,nil
            }}
            err:=lifecycleRun(t,path,"refresh","",api)
            p,e:=readPool(path);if e!=nil{t.Fatal(e)}
            if (err==nil)!=(mode=="ok"||mode=="lost-commit"){t.Fatal(mode,err)}
            if p.NodeID!=old.NodeID||p.Listen!="127.0.0.1:10001"||cancelled!=(mode=="verification-failure"){t.Fatal("rotation changed identity or wrong cancellation")}
            if committed{
                if p.Secret!=candidate||p.ConsoleTenants[0]!="updated"{t.Fatal("lost active candidate")}
            }else if p.Secret!=old.Secret{t.Fatal("failed to restore old credential")}
        })
    }
}

func TestMoveBindingAndRetirement(t *testing.T){
    for _,mode:=range []string{"move","busy","rollback","lost","rebind"}{
        t.Run(mode,func(t *testing.T){
            path,old:=lifecycleFixture(t,"a","19333")
            src,next:=lifecycleFixture(t,"b","19444")
            before,_:=os.ReadFile(path)
            state:=filepath.Join(filepath.Dir(path),"state-test")
            os.WriteFile(state,[]byte("preserved"),0600)
            retired:=false
            api:=nodeAPI{bind:func(origin,code string)(string,consumerhttp.Config,error){
                if origin!="https://private"||len(code)!=43{t.Fatal("bad code or Console")}
                return "https://origin",next,nil
            },call:func(c consumerhttp.Config,action,key string)(consumerhttp.NodeState,error){
                s,_:=fixtureNodeAction(c,action,key)
                if action=="unbind"{
                    if c.NodeID!=old.NodeID{t.Fatal("deleted the new node")}
                    p,e:=readPool(path);if e!=nil||p.NodeID!=next.NodeID{t.Fatal("retired old node before switch")}
                    retired=true
                    if mode=="rollback"{return s,consumerhttp.ErrNodeConflict}
                    if mode=="lost"||mode=="rebind"{return s,consumerhttp.ErrNodeUncertain}
                    return s,nil
                }
                if retired&&c.NodeID==old.NodeID&&mode!="rollback"{return s,consumerhttp.ErrNodeUnauthorized}
                if c.NodeID==next.NodeID&&mode=="busy"{s.Online=true}
                return s,nil
            }}
            action:="migrate";if mode=="rebind"{action="rebind"}
            err:=lifecycleRun(t,path,action,src,api)
            if (err==nil)!=(mode=="move")||retired==(mode=="busy"){t.Fatal(mode,err)}
            p,e:=readPool(path);if e!=nil{t.Fatal(e)}
            from,e:=readPool(src);if e!=nil{t.Fatal(e)}
            if p.Listen!="127.0.0.1:19333"||from.Listen!="127.0.0.1:19444"{t.Fatal("listener changed")}
            if mode=="busy"||mode=="rollback"{
                if p.Secret!=old.Secret||from.Secret!=next.Secret{t.Fatal("rollback failed")}
            }else if p.Secret!=next.Secret||mode!="rebind"&&from.Secret!=""{t.Fatal("lost or duplicate binding")}
            if got,_:=os.ReadFile(path);string(before)!=string(got){t.Fatal("business settings changed")}
            if got,_:=os.ReadFile(state);string(got)!="preserved"{t.Fatal("state lost")}
        })
    }
}

func TestUnbindAndDiscovery(t *testing.T){
    path,old:=lifecycleFixture(t,"a","19333")
    u:=poolUnit{path:path}
    api:=nodeAPI{call:fixtureNodeAction}
    status:=statusOf(u,api)
    raw,_:=json.Marshal(status)
    if strings.Contains(string(raw),old.Secret)||strings.Contains(status.summary(),old.Secret){t.Fatal("secret in status")}
    if !strings.Contains(status.summary(),` audience="test" `)||!strings.Contains(string(raw),`"audience":"test"`){t.Fatal("missing bound resource in status")}
    api.call=func(consumerhttp.Config,string,string)(consumerhttp.NodeState,error){return consumerhttp.NodeState{},consumerhttp.ErrNodeUncertain}
    offline:=statusOf(u,api)
    if offline.Error==""||!strings.Contains(offline.summary(),` audience="test" `){t.Fatal("missing configured resource or connection error")}
    if !errors.Is(lifecycleRun(t,path,"unbind","",api),consumerhttp.ErrNodeUncertain){t.Fatal("network failure ignored")}
    p,_:=readPool(path);if p.Secret!=old.Secret{t.Fatal("removed binding while offline")}
    api.call=func(consumerhttp.Config,string,string)(consumerhttp.NodeState,error){return consumerhttp.NodeState{},consumerhttp.ErrNodeUnauthorized}
    if err:=lifecycleRun(t,path,"unbind","",api);err!=nil{t.Fatal(err)}
    p,err:=readPool(path);if err!=nil||p.NodeID!=""||p.Secret!=""||p.Listen!="127.0.0.1:19333"{t.Fatal("revoked gateway not cleared")}
    if _,_,e:=gatewayBefore(gatewayPath(path),false);e!=nil{t.Fatal("cannot re-enroll",e)}
    pools:=map[string]poolUnit{"a":{pid:"123"},"b":{}}
    choices:=preferActive(poolChoices(pools,""),pools)
    if len(choices)!=1||choices[0]!="a"{t.Fatal("inactive template selected")}
    pools["b"]=poolUnit{pid:"456"}
    if len(preferActive(poolChoices(pools,""),pools))!=2{t.Fatal("ambiguous running instances")}
}

func TestConsumerProcessAndTrustPin(t *testing.T){
    root:=t.TempDir()
    proc:=filepath.Join(root,"345")
    if err:=os.Mkdir(proc,0700);err!=nil{t.Fatal(err)}
    path,old:=lifecycleFixture(t,"a","12345")
    os.WriteFile(filepath.Join(proc,"cmdline"),[]byte("/usr/local/bin/agenux\x00consumer\x00start\x00--config\x00"+path+"\x00"),0600)
    os.Symlink("/opt/agenux",filepath.Join(proc,"exe"))
    os.WriteFile(filepath.Join(proc,"cgroup"),[]byte(fmt.Sprintf("0::/user.slice/user@%d.service/app.slice/test-guard.service\n",os.Geteuid())),0600)
    u,ok:=poolProcess(proc)
    if !ok||u.pid!="345"||u.unit!="test-guard.service"||!u.user||u.path!=path{t.Fatal("incorrect service discovery")}
    dir:=filepath.Join(filepath.Dir(path),"consumer-state-routes")
    if err:=os.Mkdir(dir,0700);err!=nil{t.Fatal(err)}
    if err:=writeTemplate(filepath.Join(dir,"authority.json"),`"old-trust-domain"`);err!=nil{t.Fatal(err)}
    src,next:=lifecycleFixture(t,"b","23456")
    if err:=lifecycleRun(t,path,"migrate",src,nodeAPI{call:fixtureNodeAction});err==nil{t.Fatal("accepted incompatible trust pin")}
    a,_:=readPool(path);b,_:=readPool(src)
    if a.NodeID!=old.NodeID||b.NodeID!=next.NodeID{t.Fatal("changed bindings on failed preflight")}
}

func TestConsumerIdleProbe(t *testing.T){
    if _,err:=exec.LookPath("python3");err!=nil{t.Skip("requires Python 3")}
    script:=`
import tempfile
with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    path = root / "resource.json"
    path.write_text('{"Listen":"127.0.0.1:19462","CertFile":"local.crt"}')
    proc = root / "345"
    proc.mkdir()
    (proc / "cmdline").write_bytes(b"/bin/agenux\0consumer\0router\0--config\0" + os.fsencode(path) + b"\0")
    Path = lambda p: root if p == "/proc" else type(root)(p)
    os.geteuid = lambda: 1234
    os.path.samefile = lambda a,b: True
    rows = {"lx":[], "lt":["LISTEN 0 10 127.0.0.1:19462 0.0.0.0:* pid=345,fd=9"],
            "t":["ESTAB 0 0 10.0.0.1:50970 10.0.0.2:443 pid=345,fd=8"]}
    sockets = rows.get
    inspect("345", "/bin/agenux", True)
    rows["t"].append("ESTAB 0 0 127.0.0.1:19462 127.0.0.1:52000 pid=345,fd=12")
    try:
        inspect("345", "/bin/agenux", True)
    except RuntimeError:
        pass
    else:
        raise AssertionError("Live gateway connection did not block the operation")
`
    cmd:=exec.Command("python3","-I","-S","-c","__name__='probe'\n"+consumerProbe+script)
    if out,err:=cmd.CombinedOutput();err!=nil{t.Fatalf("%v: %s",err,out)}
}
