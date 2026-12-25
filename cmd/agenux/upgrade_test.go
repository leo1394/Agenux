package main

import (
    "net/http"
    "net/http/httptest"
    "os"
    "os/exec"
    "path/filepath"
    "runtime"
    "slices"
    "strings"
    "syscall"
    "testing"
)

func TestUpgradeProxyEnvironment(t *testing.T){
    path:=filepath.Join(t.TempDir(),"upgrade-proxy")
    keys:=[]string{"https_proxy","HTTPS_PROXY","all_proxy","ALL_PROXY","no_proxy","NO_PROXY"}
    var want []string
    for _,key:=range keys{
        t.Setenv(key,"local")
        want=append(want,key+"=local")
    }
    for _,key:=range []string{"CURL_CA_BUNDLE","CURL_HOME","SSL_CERT_FILE","PYTHONPATH","BASH_ENV"}{t.Setenv(key,"untrusted")}
    env,err:=upgradeProxyEnv(false,path)
    if err!=nil||!slices.Equal(env,want){t.Fatal("unexpected caller proxy environment",err)}
    base:=systemCommand("/usr/bin/curl").Env
    if !slices.Equal(latestReleaseCommand(env).Env,append(base,want...)){t.Fatal("unexpected discovery environment")}
    env,err=upgradeProxyEnv(true,path)
    if err!=nil||!slices.Equal(latestReleaseCommand(env).Env,base){t.Fatal("root inherited caller settings",err)}
    if err:=os.Symlink("other",path);err!=nil{t.Fatal(err)}
    if _,err:=upgradeProxyEnv(true,path);err==nil{t.Fatal("accepted indirect proxy path")}
}

func TestUpgradeAdminProxy(t *testing.T){
    for _,url:=range []string{"http://127.0.0.1:7890","https://proxy.example:8443"}{
        env,err:=parseUpgradeProxy("file",url+"\n")
        if err!=nil||!slices.Equal(env,[]string{"https_proxy="+url}){t.Fatal("valid proxy rejected",err)}
    }
    for _,bad:=range []string{"","http://user:secret@proxy","file:///tmp/socket","http://proxy:99999","http://proxy/path","http://proxy\nBASH_ENV=x","http://proxy\x00","http://host#"}{
        if _,err:=parseUpgradeProxy("file",bad);err==nil||strings.Contains(err.Error(),"secret"){t.Fatal("unsafe proxy handling")}
    }
}

func TestUpgradeDiscoveryUsesProxy(t *testing.T){
    if _,err:=os.Stat("/usr/bin/curl");err!=nil{t.Skip("requires curl")}
    seen:=make(chan string,1)
    proxy:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        select{case seen<-r.Method+" "+r.Host:default:}
        w.WriteHeader(http.StatusForbidden)
    }))
    defer proxy.Close()
    t.Setenv("https_proxy",proxy.URL)
    t.Setenv("no_proxy","")
    t.Setenv("NO_PROXY","")
    env,err:=upgradeProxyEnv(false,"")
    if err!=nil{t.Fatal(err)}
    check:=latestReleaseCommand(env)
    check.Args[len(check.Args)-1]="https://127.0.0.1:1/releases/latest"
    out,err:=check.Output()
    if err==nil&&stableTag.Match(out){t.Fatal("accepted release from rejected proxy tunnel")}
    select{
    case request:=<-seen:if request!="CONNECT 127.0.0.1:1"{t.Fatal(request)}
    default:t.Fatal("curl bypassed the proxy",err)
    }
}

func TestUpgradeStableRelease(t *testing.T){
    for _,v:=range []struct{old,next string;upgrade bool}{
        {"1.0.0","1.0.1",true},{"1.9.9","1.10.0",true},{"1.0.1","1.0.1",false},{"2.0.0","1.99.99",false},
    }{
        if newerCLI(v.old,v.next)!=v.upgrade{t.Fatal(v)}
    }
    if stableTag.MatchString("https://github.com/leo1394/Agenux/releases/tag/v1.0.1-rc1")||
        !stableTag.MatchString("https://github.com/leo1394/Agenux/releases/tag/v1.0.1"){t.Fatal("invalid release detection")}
}

func TestUpgradeUserInstallation(t *testing.T){
    if runtime.GOOS!="linux"||os.Geteuid()==0{t.Skip("unprivileged Linux installation")}
    prefix:=t.TempDir()
    root:=filepath.Join(prefix,"lib","agenux")
    release:=filepath.Join(root,"1.0.0-"+strings.Repeat("a",64))
    bin:=filepath.Join(release,"bin","agenux")
    if err:=os.MkdirAll(filepath.Dir(bin),0700);err!=nil{t.Fatal(err)}
    if err:=os.WriteFile(bin,nil,0700);err!=nil{t.Fatal(err)}
    if err:=os.Symlink(release,filepath.Join(root,"current"));err!=nil{t.Fatal(err)}
    if err:=os.WriteFile(filepath.Join(release,"install.sh"),[]byte(`[[ "$1" == --prefix && "$2" == "$TEST_PREFIX" && $EUID != 0 ]] && touch "$2/upgraded"`),0600);err!=nil{t.Fatal(err)}
    t.Setenv("TEST_PREFIX",prefix)
    if err:=upgradeCLI(bin,nil);err!=nil{t.Fatal(err)}
    if _,err:=os.Stat(filepath.Join(prefix,"upgraded"));err!=nil{t.Fatal(err)}
}

func TestManagedUpgradeTransaction(t *testing.T){
    if _,err:=exec.LookPath("python3");err!=nil{t.Skip("requires Python 3")}
    c:=exec.Command("python3","-I","-S","testdata/upgrade_managed_test.py")
    c.Stdin=strings.NewReader(managedUpgrade)
    if out,err:=c.CombinedOutput();err!=nil{t.Fatalf("%v: %s",err,out)}
}

func TestMacManagedUpgrade(t *testing.T){
    dir:=t.TempDir()
    for _,file:=range []string{"unrelated.plist","dev.agenux.consumer.plist","dev.agenux.subsystem.test.plist","dev.agenux.discovery.plist"}{
        p:=filepath.Join(dir,file)
        if e:=os.WriteFile(p,nil,0600);e!=nil{t.Fatal(e)}
        got,e:=macUnits(dir)
        if e!=nil||got!=(strings.HasPrefix(file,"dev.agenux.subsystem.")||file=="dev.agenux.discovery.plist"){t.Fatal(file,got,e)}
        if e:=os.Remove(p);e!=nil{t.Fatal(e)}
    }
    if _,err:=exec.LookPath("python3");err!=nil{t.Skip("requires Python 3")}
    c:=exec.Command("python3","-I","-S","testdata/upgrade_mac_test.py")
    c.Stdin=strings.NewReader(macTransaction)
    if out,err:=c.CombinedOutput();err!=nil{t.Fatalf("%v: %s",err,out)}
}

func TestMacUpgradeHandoff(t *testing.T){
    if os.Geteuid()==0{t.Skip("Homebrew requires a non-root user")}
    if root:=os.Getenv("AGENUX_TEST_HANDOFF_ROOT");root!=""{
        self:=filepath.Join(root,version,"bin/agenux")
        err:=syncActiveMacKeg(self,root,func(brew,formula,v string)error{
            if formula!="leo1394/agenux/agenux"||v!=version{t.Fatal(formula,v)}
            other,e:=os.Open(root);if e!=nil{t.Fatal(e)};defer other.Close()
            if syscall.Flock(int(other.Fd()),syscall.LOCK_EX|syscall.LOCK_NB)!=syscall.EWOULDBLOCK{t.Fatal("upgrade lock lost")}
            return os.WriteFile(filepath.Join(root,"synced"),[]byte(v),0600)
        })
        if os.Getenv("AGENUX_TEST_STALE")!=""{
            if err==nil||!strings.Contains(err.Error(),"active Homebrew release changed"){t.Fatal(err)}
        }else if err!=nil{t.Fatal(err)}
        return
    }
    tmp,err:=filepath.EvalSymlinks(t.TempDir());if err!=nil{t.Fatal(err)}
    root:=filepath.Join(tmp,"Cellar","agenux")
    active:=filepath.Join(root,version)
    if err=os.MkdirAll(filepath.Join(active,"bin"),0755);err!=nil{t.Fatal(err)}
    script:="#!/bin/sh\nset -eu\n[ \"$1\" = upgrade ] && [ \"$2\" = --sync-homebrew ] || exit 2\nexec \"$AGENUX_TEST_BINARY\" -test.run '^TestMacUpgradeHandoff$'\n"
    if err=os.WriteFile(filepath.Join(active,"bin/agenux"),[]byte(script),0755);err!=nil{t.Fatal(err)}
    if err=os.WriteFile(filepath.Join(tmp,"brew"),[]byte("#!/bin/sh\n[ \"$1\" = --prefix ] || exit 2\necho \"$AGENUX_TEST_PREFIX\"\n"),0755);err!=nil{t.Fatal(err)}
    exe,err:=os.Executable();if err!=nil{t.Fatal(err)}
    t.Setenv("PATH",tmp+":"+os.Getenv("PATH"))
    t.Setenv("AGENUX_TEST_HANDOFF_ROOT",root)
    t.Setenv("AGENUX_TEST_BINARY",exe)
    t.Setenv("AGENUX_TEST_PREFIX",active)
    lock,err:=os.Open(root);if err!=nil{t.Fatal(err)};defer lock.Close()
    if err=syscall.Flock(int(lock.Fd()),syscall.LOCK_EX|syscall.LOCK_NB);err!=nil{t.Fatal(err)}
    if err=handoffMacUpgrade(active,lock);err!=nil{t.Fatal(err)}
    if data,e:=os.ReadFile(filepath.Join(root,"synced"));e!=nil||string(data)!=version{t.Fatal("active release did not synchronize",e)}
    t.Setenv("AGENUX_TEST_PREFIX",root)
    t.Setenv("AGENUX_TEST_STALE","1")
    if err=handoffMacUpgrade(active,lock);err!=nil{t.Fatal(err)}
}
