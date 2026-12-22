package main

import (
    "agenux-cli/internal/transport/a2x"
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "encoding/json"
    "errors"
    "io"
    "net"
    "os"
    "os/exec"
    "os/user"
    "path/filepath"
    "regexp"
    "runtime"
    "strconv"
    "strings"
    "syscall"
    "time"
    "context"
)

const discoverySocket="/usr/local/var/run/agenux-discovery/service.sock"
var instanceNamePattern=regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
type discoveryEntry=a2x.DiscoveryEntry
type discoveryResult=a2x.DiscoveryResult
type discoveryConfig struct{
    systemName string
    ServiceUser string `json:"service_user"`
    Users []string `json:"users"`
    Agent string `json:"agent"`
    Transport string `json:"transport"`
    MFA bool `json:"mfa"`
    Identities map[string]string `json:"account_identities"`
}

func trustedDiscoveryPath(path string,owner uint32)error{
    st,err:=os.Lstat(path);if err!=nil{return err}
    info,ok:=st.Sys().(*syscall.Stat_t)
    if !ok||info.Uid!=owner||st.Mode()&os.ModeSymlink!=0||st.Mode().Perm()&0022!=0{return errors.New("unsafe discovery path")}
    return nil
}
func readTrustedManagementConfig(path string,owner uint32,destination any)error{
    if err:=trustedDiscoveryPath(filepath.Dir(path),owner);err!=nil{return err}
    fd,err:=syscall.Open(path,syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0);if err!=nil{return err}
    file:=os.NewFile(uintptr(fd),path);defer file.Close()
    st,err:=file.Stat();if err!=nil{return err}
    if !st.Mode().IsRegular()||st.Sys().(*syscall.Stat_t).Uid!=owner||st.Mode().Perm()&0022!=0||st.Size()>65536{return errors.New("unsafe discovery config")}
    decoder:=json.NewDecoder(file);if err=decoder.Decode(destination);err!=nil{return err}
    var extra any;if decoder.Decode(&extra)!=io.EOF{return errors.New("invalid discovery config")}
    return nil
}
func readDiscoveryConfig(path string,owner uint32)(discoveryConfig,error){
    var c discoveryConfig
    var d candidateDeployment
    if err:=readTrustedManagementConfig(path,owner,&d);err!=nil{return c,err}
    if d.Version!=2||d.Scope!="production"||!validDeploymentScope(d)||!instanceNamePattern.MatchString(d.Core.InstanceName)||!adapter.Lookup(d.Core.AgentType).System(){return c,errors.New("invalid production service configuration")}
    c.systemName=d.Core.InstanceName
    c.Agent=d.Core.AgentType
    c.Transport="subsystem"
    c.MFA=true
    if d.RuntimeOnly{c.Transport="https";c.MFA=false}
    c.ServiceUser="isolated-control"
    c.Identities=map[string]string{}
    for _,account:=range d.Allowed{c.Users=append(c.Users,account.Name);c.Identities[account.Name]=account.Identity}
    return c,nil
}
func currentAccountIdentity(account *user.User)(string,error){
    if runtime.GOOS=="darwin"{
        ctx,cancel:=context.WithTimeout(context.Background(),2*time.Second);defer cancel()
        out,err:=exec.CommandContext(ctx,"/usr/bin/dscl",".","-read","/Users/"+account.Username,"GeneratedUID").Output();if err!=nil{return "",err}
        parts:=strings.Fields(string(out));if len(parts)!=2||parts[0]!="GeneratedUID:"||!identity.ValidPrincipalID(strings.ToLower(parts[1])){return "",errors.New("unknown account identity")}
        return strings.ToLower(parts[1]),nil
    }
    st,err:=os.Stat(account.HomeDir);if err!=nil{return "",err};info:=st.Sys().(*syscall.Stat_t)
    return account.Uid+":"+account.HomeDir+":"+strconv.FormatUint(uint64(info.Dev),10)+":"+strconv.FormatUint(uint64(info.Ino),10),nil
}
func discoverRows(base,units string,linux bool,owner uint32,account *user.User,identity string,running func(string)bool)(discoveryResult,error){
    result:=discoveryResult{Version:1,Instances:[]discoveryEntry{}}
    if err:=trustedDiscoveryPath(base,owner);err!=nil{if os.IsNotExist(err){return result,nil};return result,err}
    names:=[]string{"default"}
    nested:=filepath.Join(base,"instances")
    if _,err:=os.Lstat(nested);err==nil{
        if err=trustedDiscoveryPath(nested,owner);err!=nil{return result,err}
        dirs,err:=os.ReadDir(nested);if err!=nil{return result,err}
        if len(dirs)>1024{return result,errors.New("too many instance directories")}
        for _,dir:=range dirs{if dir.IsDir()&&dir.Name()!="default"&&instanceNamePattern.MatchString(dir.Name()){names=append(names,dir.Name())}}
    }else if !os.IsNotExist(err){return result,err}
    for _,name:=range names{
        dir:=base;label:="dev.agenux.subsystem.plist";unit:="agenux.service"
        if name!="default"{dir=filepath.Join(nested,name);label="dev.agenux.subsystem."+name+".plist";unit="agenux-"+name+".service"}
        if linux{label=unit}
        if err:=trustedDiscoveryPath(filepath.Join(units,label),owner);err!=nil{if os.IsNotExist(err){continue};return result,err}
        resolved,err:=resolvedManagementBase(dir,name,owner);if err!=nil{return result,err};dir=resolved
        c,err:=readDiscoveryConfig(filepath.Join(dir,"config.json"),owner);if err!=nil{return result,err}
        if c.systemName!=name{return result,errors.New("system instance name mismatch")}
        if identity==""||c.Identities[account.Username]!=identity{continue}
        allowed:=c.Users==nil
        for _,name:=range c.Users{if name==account.Username{allowed=true}}
        if !allowed{continue}
        kind:=c.Agent
        state:="stopped";if running(name){state="running"}
        result.Instances=append(result.Instances,discoveryEntry{Name:name,Type:kind,Status:state})
        if len(result.Instances)>128{return result,errors.New("too many accessible instances")}
    }
    return result,nil
}
func discoveryForUID(uid uint32)(discoveryResult,error){
    empty:=discoveryResult{Version:1,Instances:[]discoveryEntry{}}
    account,err:=user.LookupId(strconv.FormatUint(uint64(uid),10));if err!=nil{return empty,err}
    if !principalAccess(ingressPrincipal{UID:uid,Username:account.Username}){return empty,nil}
    identity,err:=currentAccountIdentity(account);if err!=nil{return empty,err}
    base,units:="/Library/Application Support/AgenuxSubsystem","/Library/LaunchDaemons"
    linux:=runtime.GOOS=="linux";if linux{base="/var/lib/agenux-deployment";units="/etc/systemd/system"}
    return discoverRows(base,units,linux,0,account,identity,func(name string)bool{
        dir,_,_,err:=hostManagementReader().paths(name);if err!=nil{return false}
        cfg,err:=readCandidateDeployment(filepath.Join(dir,"config.json"))
        if err!=nil||cfg.Scope!="production"||cfg.Core.InstanceName!=name{return false}
        conn,err:=candidateConnection(cfg.PublicSocket);if err!=nil{return false}
        conn.Close();return true
    })
}
func discoveryPeer(peer *net.UnixConn,lookup func(uint32)(discoveryResult,error)){
    a2x.DiscoveryPeer(peer,lookup,peerUID)
}
func serveDiscovery()error{return a2x.ServeDiscovery(discoverySocket,discoveryForUID,peerUID,trustedDiscoveryPath)}
func discover()error{return a2x.Discover(discoverySocket,peerUID,trustedDiscoveryPath,os.Stdout)}
