//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/platform"
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "encoding/json"
    "os"
    "runtime"
    "slices"
    "testing"
)
func isolationFixture()isolationDocument{
    return isolationDocument{Version:1,ControlUID:501,ControlGID:501,Profiles:[]IsolatedProfile{{Principal:"00000000-0000-4000-8000-000000000001",UID:701,GID:701,Username:"agent-fixture",Home:"/var/agenux/home/p1",Native:adapter.Profile{Type:"opencode",Executable:"/opt/agenux/opencode",DataRoot:"/var/agenux/data",Environment:[]string{"HOME=/var/agenux/home/p1","TERM=xterm-256color","PATH=/usr/bin:/bin"}}}}}
}
func TestIsolationPolicyRejectsUnsafeIdentityAndEnvironment(t *testing.T){
    cases:=[]struct{name string;change func(*isolationDocument)}{
        {"root",func(d *isolationDocument){d.Profiles[0].UID=0}},
        {"controller",func(d *isolationDocument){d.Profiles[0].UID=d.ControlUID}},
        {"shared-execution-uid",func(d *isolationDocument){p:=d.Profiles[0];p.Principal="00000000-0000-4000-8000-000000000002";d.Profiles=append(d.Profiles,p)}},
        {"group-root",func(d *isolationDocument){d.Profiles[0].GID=0}},
        {"path-traversal",func(d *isolationDocument){d.Profiles[0].Native.DataRoot="/var/../etc"}},
        {"loader-injection",func(d *isolationDocument){d.Profiles[0].Native.Environment=append(d.Profiles[0].Native.Environment,"DYLD_INSERT_LIBRARIES=/evil")}},
        {"home-rebind",func(d *isolationDocument){d.Profiles[0].Native.Environment=[]string{"HOME=/other"}}},
        {"inherited-home",func(d *isolationDocument){d.Profiles[0].Native.Environment=nil}},
    }
    good,_:=json.Marshal(isolationFixture());if _,err:=parseIsolation(good);err!=nil{t.Fatal(err)}
    for _,tc:=range cases{t.Run(tc.name,func(t *testing.T){d:=isolationFixture();tc.change(&d);data,_:=json.Marshal(d);if _,err:=parseIsolation(data);err!=ErrIsolation{t.Fatal(err)}})}
}
func TestIsolationNeverFallsBackToCurrentUID(t *testing.T){
    if os.Geteuid()==0{t.Skip("this denial test requires non-root")}
    if _,err:=LoadIsolatedPolicy("/nonexistent/policy.json");err!=ErrIsolation{t.Fatal(err)}
    policy:=&IsolatedPolicy{controlUID:uint32(os.Getuid()),profiles:map[string]IsolatedProfile{}}
    if _,err:=policy.Start(identity.Principal{},"00000000-0000-4000-8000-000000000001",adapter.Plan{},80,24);err!=ErrIsolation{t.Fatal(err)}
}
func TestIsolationRejectsUserWritablePaths(t *testing.T){
    root:=t.TempDir();if platform.RootPath(root,true)!=ErrIsolation{t.Fatal("unprivileged directory accepted")}
}

func TestIsolationConfigurationPathsArePrincipalAndTypeBound(t *testing.T){
    for _,kind:=range []string{"pi","opencode"}{
        t.Run(kind,func(t *testing.T){
            d:=isolationFixture();n:=&d.Profiles[0].Native;n.Type=kind
            key,suffix:="XDG_CONFIG_HOME",".xdg-config"
            if kind=="pi"{key="PI_CODING_AGENT_DIR";suffix=".pi-config";n.PiEntry="/opt/agenux/pi.js";n.Bridge="/opt/agenux/bridge.ts"}
            good:=key+"="+n.DataRoot+"/"+d.Profiles[0].Principal+"/"+suffix
            for _,entry:=range []string{good,key+"=/other",key+"="+n.DataRoot+"/00000000-0000-4000-8000-000000000002/"+suffix}{
                n.Environment=append(n.Environment,entry);raw,_:=json.Marshal(d);_,err:=parseIsolation(raw)
                if entry==good&&err!=nil{t.Fatal(err)};if entry!=good&&err!=ErrIsolation{t.Fatalf("cross-identity configuration accepted: %v",err)}
                n.Environment=n.Environment[:len(n.Environment)-1]
            }
            wrong:="PI_CODING_AGENT_DIR";if kind=="pi"{wrong="XDG_CONFIG_HOME"}
            n.Environment=append(n.Environment,wrong+"="+n.DataRoot+"/"+d.Profiles[0].Principal+"/"+suffix);raw,_:=json.Marshal(d)
            if _,err:=parseIsolation(raw);err!=ErrIsolation{t.Fatal("wrong adapter configuration accepted",err)}
        })
    }
}

func TestIsolationExplicitHTTPProxy(t *testing.T){
    for _,value:=range []string{"http://127.0.0.1:10801","https://proxy.example:8443"}{
        d:=isolationFixture();d.Profiles[0].Native.Environment=append(d.Profiles[0].Native.Environment,"HTTPS_PROXY="+value)
        raw,_:=json.Marshal(d);if _,err:=parseIsolation(raw);err!=nil{t.Fatalf("explicit proxy rejected: %v",err)}
    }
    for _,entry:=range []string{"HTTPS_PROXY=","HTTPS_PROXY=file:///tmp/socket","HTTPS_PROXY=http://user:password@localhost:10801","HTTPS_PROXY=http://localhost:10801/path","HTTPS_PROXY=http://localhost:10801?token=x","HTTPS_PROXY=http://localhost:10801#fragment","HTTPS_PROXY=http://localhost:99999","HTTPS_PROXY=http://localhost:10801\nINJECT=x","NODE_OPTIONS=--require=/tmp/evil.js","ALL_PROXY=socks5://localhost:10800"}{
        d:=isolationFixture();d.Profiles[0].Native.Environment=append(d.Profiles[0].Native.Environment,entry)
        raw,_:=json.Marshal(d);if _,err:=parseIsolation(raw);err!=ErrIsolation{t.Fatalf("unsafe environment accepted: %q",entry)}
    }
}

func TestLoginProfilesMaySharePrimaryGroupOnlyWithOtherLogins(t *testing.T){
    for _,modes:=range [][2]bool{{true,true},{false,true},{true,false},{false,false}}{
        doc:=isolationFixture();doc.Profiles[0].SSHLogin=modes[0]
        second:=doc.Profiles[0];second.SSHLogin=modes[1];second.UID++;second.Principal="00000000-0000-4000-8000-000000000002"
        doc.Profiles=append(doc.Profiles,second)
        raw,err:=json.Marshal(doc);if err!=nil{t.Fatal(err)}
        _,err=parseIsolation(raw)
        if (err==nil)!=(modes[0]&&modes[1]){t.Fatal(modes,err)}
    }
}

func TestLoginCredentialSupplementaryGroups(t *testing.T){
    for _,count:=range []int{0,1,15,16,17,64}{
        p:=isolationFixture().Profiles[0]
        p.SSHLogin=true
        for i:=0;i<count;i++{p.groups=append(p.groups,uint32(1000+count-i))}
        original:=slices.Clone(p.groups)
        cred:=p.credential()
        if cred.Uid!=p.UID||cred.Gid!=p.GID||cred.NoSetGroups{t.Fatal("login identity not explicitly set")}
        want:=original
        if runtime.GOOS=="darwin"&&count>16{want=original[:16]}
        if !slices.Equal(cred.Groups,want){t.Fatalf("%s: %d supplementary groups: got %v, want %v",runtime.GOOS,count,cred.Groups,want)}
        if !slices.Equal(p.groups,original){t.Fatal("login group membership changed")}
    }
}

func TestFixedExecutorDoesNotInheritLoginIdentity(t *testing.T){
    p:=isolationFixture().Profiles[0]
    p.SSHLogin=true;p.groups=[]uint32{20,80}
    if _,err:=p.fixedExecutor();err==nil{t.Fatal("missing task identity accepted")}
    p.TaskExecutor=&TaskIdentity{Username:"worker",UID:801,GID:802,Home:"/srv/worker"}
    p.Native.Environment=[]string{"HOME=/Users/owner","PI_CODING_AGENT_DIR=/Users/owner/private","PATH=/usr/bin:/bin"}
    executor,err:=p.fixedExecutor();if err!=nil{t.Fatal(err)}
    cred:=executor.credential()
    if cred.Uid!=801||cred.Gid!=802||len(cred.Groups)!=0||executor.Home!="/srv/worker"{t.Fatal("wrong task identity")}
    if len(executor.Native.Environment)!=2||executor.Native.Environment[0]!="HOME=/srv/worker"{t.Fatal("task inherited owner environment")}
    if p.credential().Uid==801||len(p.groups)!=2||p.Native.Environment[0]!="HOME=/Users/owner"{t.Fatal("owner profile mutated")}
}

func TestLoginPluginScope(t *testing.T){
    p:=IsolatedProfile{SSHLogin:true,UID:501,Home:"/Users/owner"}
    if loginPluginAllowed(p,p.Home,0)||loginPluginAllowed(p,p.Home,502){t.Fatal("foreign or remote login home")}
    if !loginPluginAllowed(p,p.Home,501)||!loginPluginAllowed(p,"/private/isolated",0){t.Fatal("authorized storage rejected")}
}
