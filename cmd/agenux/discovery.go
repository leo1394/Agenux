package main

import (
    "agenux-cli/internal/identity"
    "encoding/json"
    "errors"
    "io"
    "net"
    "os"
    "os/exec"
    "os/signal"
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
type discoveryEntry struct{Name string `json:"name"`;Type string `json:"type"`;Status string `json:"status"`}
type discoveryResult struct{Version int `json:"version"`;Instances []discoveryEntry `json:"instances"`}
type discoveryConfig struct{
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
    var c discoveryConfig;var raw json.RawMessage;if err:=readTrustedManagementConfig(path,owner,&raw);err!=nil{return c,err}
    var version struct{Version int;Scope string};if json.Unmarshal(raw,&version)!=nil{return c,errors.New("invalid service configuration")}
    if version.Scope=="production"||version.Version==2{var deployment candidateDeployment;if json.Unmarshal(raw,&deployment)!=nil||!validDeploymentScope(deployment){return c,errors.New("invalid production service configuration")};c.Agent=deployment.Core.AgentType;c.Transport="subsystem";c.MFA=true;c.ServiceUser="isolated-control";c.Identities=map[string]string{};for _,account:=range deployment.Allowed{c.Users=append(c.Users,account.Name);c.Identities[account.Name]=account.Identity};return c,nil}
    err:=json.Unmarshal(raw,&c);return c,err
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
        if c.Identities[account.Username]!=identity{continue}
        allowed:=c.Users==nil
        for _,name:=range c.Users{if name==account.Username{allowed=true}}
        if !allowed{continue}
        kind:=c.Agent;if kind==""{kind="pi"};if !identifier.MatchString(kind){return result,errors.New("invalid agent type")}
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
        conn,err:=localIngress(name)
        if err!=nil{return false};conn.Close();return true
    })
}
func discoveryPeer(peer *net.UnixConn,lookup func(uint32)(discoveryResult,error)){
    defer peer.Close();peer.SetDeadline(time.Now().Add(20*time.Second))
    raw,err:=peer.SyscallConn();if err!=nil{return};var uid uint32;var credErr error
    if raw.Control(func(fd uintptr){uid,credErr=peerUID(int(fd))})!=nil||credErr!=nil{return}
    result,err:=lookup(uid);if err!=nil{return}
    data,err:=json.Marshal(result);if err!=nil||len(data)+1>65536{return}
    peer.Write(append(data,'\n'))
}
func serveDiscovery()error{
    if os.Geteuid()!=0{return errors.New("discovery service requires root")}
    if err:=trustedDiscoveryPath(filepath.Dir(discoverySocket),0);err!=nil{return err}
    if st,err:=os.Lstat(discoverySocket);err==nil{
        if st.Mode()&os.ModeSocket==0||st.Sys().(*syscall.Stat_t).Uid!=0{return errors.New("unsafe discovery socket")}
        probe,e:=net.DialTimeout("unix",discoverySocket,time.Second);if e==nil{probe.Close();return errors.New("discovery already running")}
        if err=os.Remove(discoverySocket);err!=nil{return err}
    }else if !os.IsNotExist(err){return err}
    listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:discoverySocket,Net:"unix"});if err!=nil{return err};defer listener.Close()
    if err=os.Chmod(discoverySocket,0666);err!=nil{return err}
    signals:=make(chan os.Signal,1);signal.Notify(signals,syscall.SIGTERM,syscall.SIGINT);defer signal.Stop(signals)
    done:=make(chan struct{});defer close(done)
    go func(){select{case <-signals:listener.Close();case <-done:}}()
    slots:=make(chan struct{},8)
    for{peer,err:=listener.AcceptUnix();if err!=nil{if errors.Is(err,net.ErrClosed){return nil};return err}
        select{case slots<-struct{}{}:go func(){defer func(){<-slots}();discoveryPeer(peer,discoveryForUID)}();default:peer.Close()}
    }
}
func discover()error{
    if err:=trustedDiscoveryPath(filepath.Dir(discoverySocket),0);err!=nil{return errors.New("Agenux discovery service unavailable")}
    st,err:=os.Lstat(discoverySocket);if err!=nil||st.Mode()&os.ModeSocket==0||st.Sys().(*syscall.Stat_t).Uid!=0{return errors.New("Agenux discovery service unavailable")}
    conn,err:=net.DialTimeout("unix",discoverySocket,3*time.Second);if err!=nil{return errors.New("Agenux discovery service unavailable")};defer conn.Close()
    conn.SetDeadline(time.Now().Add(20*time.Second))
    raw,err:=conn.(*net.UnixConn).SyscallConn();if err!=nil{return err};var uid uint32;var credErr error
    if raw.Control(func(fd uintptr){uid,credErr=peerUID(int(fd))})!=nil||credErr!=nil||uid!=0{return errors.New("untrusted discovery service")}
    data,err:=io.ReadAll(io.LimitReader(conn,65537));if err!=nil||len(data)>65536{return errors.New("invalid discovery response")}
    var result discoveryResult;if json.Unmarshal(data,&result)!=nil||result.Version!=1||result.Instances==nil||len(result.Instances)>128{return errors.New("invalid discovery response")}
    return json.NewEncoder(os.Stdout).Encode(result)
}
