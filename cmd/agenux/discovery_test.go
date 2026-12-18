package main

import (
    "agenux-cli/internal/core"
    "agenux-cli/internal/deployment"
    "agenux-cli/internal/identity"
    "encoding/json"
    "slices"
    "net"
    "os"
    "os/user"
    "path/filepath"
    "testing"
)

func discoveryFixture(t *testing.T,name string,c discoveryConfig)(string,string){
    t.Helper();root:=t.TempDir();base:=filepath.Join(root,"state");units:=filepath.Join(root,"units")
    os.MkdirAll(base,0700);os.MkdirAll(units,0700)
    addDiscoveryFixture(t,base,units,name,c)
    return base,units
}
func addDiscoveryFixture(t *testing.T,base,units,name string,c discoveryConfig){
    t.Helper();dir:=base;label:="agenux.service"
    if name!="default"{dir=filepath.Join(base,"instances",name);label="agenux-"+name+".service"}
    if err:=os.MkdirAll(dir,0700);err!=nil{t.Fatal(err)}
    if c.Agent==""{c.Agent="pi"}
    d:=candidateDeployment{Version:2,Scope:"production",Core:core.Config{InstanceName:name,AgentType:c.Agent},
        Principals:[]identity.Principal{{Username:"fixture"}},Pins:map[string]string{"/opt/fixture":"fixture"}}
    for user,id:=range c.Identities{
        if c.Users==nil||slices.Contains(c.Users,user){d.Allowed=append(d.Allowed,deployment.Account{Name:user,Identity:id})}
    }
    data,_:=json.Marshal(d);if err:=os.WriteFile(filepath.Join(dir,"config.json"),data,0600);err!=nil{t.Fatal(err)}
    os.WriteFile(filepath.Join(units,label),[]byte("fixture"),0600)
}
func TestDiscoveryScopesIdentityAllowlistAndStoppedInstances(t *testing.T){
    c:=discoveryConfig{Agent:"pi",Identities:map[string]string{"alice":"identity-a","bob":"identity-b"}}
    base,units:=discoveryFixture(t,"default",c)
    c.Agent="opencode";c.Users=[]string{"alice"};addDiscoveryFixture(t,base,units,"opencode-main",c)
    account:=&user.User{Username:"alice"}
    result,err:=discoverRows(base,units,true,uint32(os.Getuid()),account,"identity-a",func(name string)bool{return name=="default"})
    if err!=nil||len(result.Instances)!=2{t.Fatal(result,err)}
    if result.Instances[1].Name!="opencode-main"||result.Instances[1].Status!="stopped"||result.Instances[1].Type!="opencode"{t.Fatal(result)}
    account.Username="bob";result,err=discoverRows(base,units,true,uint32(os.Getuid()),account,"identity-b",func(string)bool{return true})
    if err!=nil||len(result.Instances)!=1||result.Instances[0].Name!="default"{t.Fatal(result,err)}
    result,err=discoverRows(base,units,true,uint32(os.Getuid()),account,"recreated-account",func(string)bool{return true})
    if err!=nil||len(result.Instances)!=0{t.Fatal(result,err)}
}
func TestDiscoveryOnlyNamedAndNoRegisteredInstances(t *testing.T){
    base,units:=discoveryFixture(t,"only",discoveryConfig{Agent:"opencode",Identities:map[string]string{"alice":"id"}})
    rows,err:=discoverRows(base,units,true,uint32(os.Getuid()),&user.User{Username:"alice"},"id",func(string)bool{return true})
    if err!=nil||len(rows.Instances)!=1||rows.Instances[0].Name!="only"{t.Fatal(rows,err)}
    os.Remove(filepath.Join(units,"agenux-only.service"))
    rows,err=discoverRows(base,units,true,uint32(os.Getuid()),&user.User{Username:"alice"},"id",func(string)bool{return true})
    if err!=nil||len(rows.Instances)!=0{t.Fatal(rows,err)}
}
func TestDiscoveryRejectsWritableAndSymlinkConfig(t *testing.T){
    base,units:=discoveryFixture(t,"default",discoveryConfig{Identities:map[string]string{"alice":"id"}})
    file:=filepath.Join(base,"config.json");os.Chmod(file,0666)
    query:=func()error{_,err:=discoverRows(base,units,true,uint32(os.Getuid()),&user.User{Username:"alice"},"id",func(string)bool{return true});return err}
    if query()==nil{t.Fatal("accepted writable config")}
    os.Rename(file,file+".saved");os.Symlink(file+".saved",file)
    if query()==nil{t.Fatal("accepted symlink config")}
}
func TestDiscoveryUsesKernelPeerUIDWithoutCallerPayload(t *testing.T){
    dir,err:=os.MkdirTemp("","ag-dis-");if err!=nil{t.Fatal(err)};defer os.RemoveAll(dir)
    socket:=filepath.Join(dir,"d.sock");listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:socket,Net:"unix"});if err!=nil{t.Fatal(err)};defer listener.Close()
    seen:=make(chan uint32,1)
    go func(){p,e:=listener.AcceptUnix();if e==nil{discoveryPeer(p,func(uid uint32)(discoveryResult,error){seen<-uid;return discoveryResult{Version:1,Instances:[]discoveryEntry{}},nil})}}()
    peer,err:=net.Dial("unix",socket);if err!=nil{t.Fatal(err)};defer peer.Close()
    peer.Write([]byte(`{"uid":0,"username":"root"}`))
    var result discoveryResult;if err=json.NewDecoder(peer).Decode(&result);err!=nil{t.Fatal(err)}
    if uid:=<-seen;uid!=uint32(os.Getuid()){t.Fatalf("wrong UID: %d",uid)}
    if result.Version!=1||result.Instances==nil{t.Fatal(result)}
}
