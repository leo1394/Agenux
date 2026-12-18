package main

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/core"
    "agenux-cli/internal/identity"
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "net"
    "os"
    "os/exec"
    "os/signal"
    "os/user"
    "path/filepath"
    "runtime"
    "strings"
    "syscall"
    "time"
)

type userInstance struct{
    adapter.UserProfile
    A2XSlotMode core.SlotMode
    A2XMaxSlots int
    name string
}
func readUserInstance(dir,name string)(*userInstance,error){
    if !instanceNamePattern.MatchString(name)||name=="default"||name=="discover"{return nil,nil}
    path:=filepath.Join(dir,name+".json")
    if _,err:=os.Lstat(path);os.IsNotExist(err){return nil,nil}else if err!=nil{return nil,err}
    if identity.OwnedPath(dir,os.ModeDir,true)!=nil||identity.OwnedPath(path,0,true)!=nil{return nil,errors.New("unsafe user instance registration")}
    if _,err:=os.Lstat(filepath.Join("/etc/agenux-endpoints",name+".json"));!os.IsNotExist(err){return nil,errors.New("conflicting system instance")}
    i:=&userInstance{name:name}
    if err:=readTrustedManagementConfig(path,uint32(os.Getuid()),i);err!=nil{return nil,err}
    if !(core.Config{A2XSlotMode:i.A2XSlotMode,A2XMaxSlots:i.A2XMaxSlots}).ValidA2XSlots(){return nil,core.ErrConfig}
    if err:=i.Validate();err!=nil{return nil,err}
    return i,nil
}
func dispatchUserInstance(args []string)(bool,error){
    if runtime.GOOS!="linux"||os.Getuid()==0||os.Geteuid()!=os.Getuid()||len(args)==0{return false,nil}
    list:=args[0]=="instances"&&len(args)>1&&args[1]=="--user"
    name:=os.Getenv("AGENUX_INSTANCE")
    if !list&&(name==""||name=="default"){return false,nil}
    home,err:=os.UserHomeDir();if err!=nil{return true,err}
    dir:=filepath.Join(home,".config","agenux","instances")
    if list{return true,listUserInstances(dir,args[2:])}
    switch args[0]{case "agent","session","mfa","service","runtime","stdio":default:return false,nil}
    i,err:=readUserInstance(dir,name);if err!=nil{return true,err}
    if i==nil{return false,nil}
    syscall.Umask(0077)
    return true,i.run(args)
}
func listUserInstances(dir string,args []string)error{
    if len(args)>1||len(args)==1&&args[0]!="--json"{return errors.New("usage: agenux instances --user [--json]")}
    files,err:=os.ReadDir(dir);if err!=nil&&!os.IsNotExist(err){return err}
    result:=discoveryResult{Version:1,Instances:[]discoveryEntry{}}
    for _,f:=range files{
        if !strings.HasSuffix(f.Name(),".json"){continue}
        i,e:=readUserInstance(dir,strings.TrimSuffix(f.Name(),".json"));if e!=nil{return e};if i==nil{continue}
        state,e:=i.state();if e!=nil{return e}
        result.Instances=append(result.Instances,discoveryEntry{Name:i.name,Type:i.Type,Status:state})
    }
    if len(args)==1{return json.NewEncoder(os.Stdout).Encode(result)}
    fmt.Println("NAME\tAGENT\tSTATE")
    for _,row:=range result.Instances{fmt.Printf("%s\t%s\t%s\n",row.Name,row.Type,row.Status)}
    return nil
}
func(i *userInstance)unit()string{return "agenux-instance@"+i.name+".service"}
func(i *userInstance)socket()string{return filepath.Join(i.Root,"state","service.sock")}
func(i *userInstance)systemctl(args ...string)error{
    cmd:=exec.Command("/usr/bin/systemctl",append(append([]string{"--user"},args...),i.unit())...)
    cmd.Stdout=os.Stdout;cmd.Stderr=os.Stderr;return cmd.Run()
}
func(i *userInstance)property(name string)(string,error){
    raw,err:=exec.Command("/usr/bin/systemctl","--user","show","--value","-p",name,i.unit()).Output()
    return strings.TrimSpace(string(raw)),err
}
func(i *userInstance)state()(string,error){
    state,err:=i.property("ActiveState");if err!=nil{return "",err}
    if state=="inactive"{
        if _,e:=os.Lstat(filepath.Join(i.Root,"state","mfa.key"));os.IsNotExist(e){return "awaiting-mfa",nil}
    }
    return state,nil
}
func(i *userInstance)run(args []string)error{
    action:=strings.Join(args," ")
    switch args[0]{
    case "agent":
        rest:=args[1:];if len(rest)>0&&rest[0]=="--"{rest=rest[1:]}
        plan,err:=i.Plan("");if err!=nil{return err}
        return executeNativeAgent(nativeAgentPlan{executable:plan.Executable,args:adapter.Lookup(i.Type).ConfigurationArgs(rest),environment:plan.Environment,directory:plan.Directory},os.Stdin,os.Stdout,os.Stderr)
    case "session":return sessionUsing(args[1:],i.connect)
    case "mfa":return i.mfa(action)
    case "service":
        switch action{
        case "service run":return i.serve()
        case "service status":
            state,e:=i.state();if e!=nil{return e}
            boot,e:=i.property("UnitFileState");if e!=nil{return e}
            fmt.Printf("Instance: %s\nAgent: %s\nScope: user\nState: %s\nStartup: %s\n",i.name,i.Type,state,boot);return nil
        case "service start":return i.systemctl("enable","--now")
        case "service stop":return i.systemctl("stop")
        case "service stop --forever":return i.systemctl("disable","--now")
        case "service restart":return i.systemctl("restart")
        case "service logs","service logs --follow":
            flags:=[]string{"--user","--no-pager","-u",i.unit()};if len(args)==3{flags=append(flags,"--follow")}
            cmd:=exec.Command("/usr/bin/journalctl",flags...);cmd.Stdout=os.Stdout;cmd.Stderr=os.Stderr;return cmd.Run()
        }
    }
    return errors.New("unsupported user instance operation, use agent, session, mfa or service")
}
func(i *userInstance)mfa(action string)error{
    u,e:=user.Current();if e!=nil{return e}
    c:=nativeAgentContext{home:filepath.Join(i.Root,"state"),account:u}
    if action=="mfa status"{
        c.config=&nativeManagementConfig{discoveryConfig:discoveryConfig{MFA:true}}
        return mfaStatusFor(c,os.Stdout)
    }
    if action!="mfa enroll"&&action!="mfa rotate"{return errors.New("usage: mfa enroll | status | rotate")}
    control:=mfaServiceControl{
        running:func()(bool,error){v,e:=i.property("ActiveState");if e!=nil{return false,e};if v!="active"&&v!="inactive"&&v!="failed"{return false,errors.New("instance changing state")};return v=="active",nil},
        stop:func()error{return i.systemctl("stop")},start:func()error{return i.systemctl("start")},
    }
    if e=mfaForContext(strings.TrimPrefix(action,"mfa "),i.name,hostManagementReader(),c,&control);e!=nil{return e}
    if action=="mfa enroll"{
        boot,e:=i.property("UnitFileState");if e!=nil{return e}
        if boot=="enabled"{return i.systemctl("start")}
    }
    return nil
}
func(i *userInstance)serve()error{
    state:=filepath.Join(i.Root,"state")
    if _,e:=os.Lstat(filepath.Join(state,"mfa.key"));os.IsNotExist(e){fmt.Println("Waiting for MFA enrollment");return nil}
    if identity.OwnedPath(filepath.Join(i.Root,"instance-id"),0,true)!=nil{return core.ErrConfig}
    data,e:=os.ReadFile(filepath.Join(i.Root,"instance-id"));if e!=nil{return e}
    config:=core.Config{A2XSlotMode:i.A2XSlotMode,A2XMaxSlots:i.A2XMaxSlots,BuildVersion:version,Home:state,InstanceName:i.name,InstanceID:strings.TrimSpace(string(data)),AgentType:i.Type}
    server,e:=core.OpenUserInstance(config,i.UserProfile);if e!=nil{return e}
    defer server.Close()
    socket:=i.socket()
    if _,e=os.Lstat(socket);e==nil{
        if identity.OwnedPath(socket,os.ModeSocket,true)!=nil{return errors.New("invalid socket")}
        if e=os.Remove(socket);e!=nil{return e}
    }
    listener,e:=net.ListenUnix("unix",&net.UnixAddr{Name:socket,Net:"unix"});if e!=nil{return e}
    defer listener.Close()
    ctx,cancel:=signal.NotifyContext(context.Background(),syscall.SIGINT,syscall.SIGTERM);defer cancel()
    return server.ServeListener(ctx,listener)
}
func(i *userInstance)connect(instance string)(*net.UnixConn,error){
    if instance!=i.name||identity.OwnedPath(i.socket(),os.ModeSocket,true)!=nil{return nil,errors.New("instance unavailable, check service status and MFA enrollment")}
    conn,e:=net.DialTimeout("unix",i.socket(),5*time.Second);if e!=nil{return nil,e}
    peer:=conn.(*net.UnixConn)
    raw,e:=peer.SyscallConn();if e!=nil{peer.Close();return nil,e}
    var uid uint32;var err error
    e=raw.Control(func(fd uintptr){uid,err=identity.PeerUID(int(fd))})
    if e!=nil||err!=nil||uid!=uint32(os.Getuid()){peer.Close();return nil,errors.New("wrong instance owner")}
    return peer,nil
}
