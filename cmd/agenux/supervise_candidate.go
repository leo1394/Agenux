package main

import (
    "agenux-cli/internal/runtime"
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/core"
    "agenux-cli/internal/deployment"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/supervisor"
    "agenux-cli/internal/task"
    "context"
    "encoding/json"
    "errors"
    "io"
    "log"
    "net"
    "os"
    "os/exec"
    "os/signal"
    "os/user"
    "path/filepath"
    "runtime"
    "strconv"
    "syscall"
    "time"
)

type candidateDeployment struct{
    Version int
    Scope string
    Principals []identity.Principal
    Pins map[string]string
    Core core.Config
    Binary,BrokerBinary,Policy,BrokerSocket,PublicSocket string
    RuntimeOnly bool `json:",omitempty"`
    Allowed []deployment.Account
    Tasks []task.Profile
}
func readCandidateDeployment(path string)(candidateDeployment,error){
    var c candidateDeployment
    if os.Geteuid()!=0||execution.ValidateAdministratorPath(path,false)!=nil{return c,errors.New("untrusted candidate deployment")}
    file,err:=os.Open(path);if err!=nil{return c,err};defer file.Close();st,err:=file.Stat();if err!=nil{return c,err}
    if st.Mode().Perm()!=0600||st.Size()>65536{return c,errors.New("invalid candidate deployment file")}
    decoder:=json.NewDecoder(io.LimitReader(file,65537));decoder.DisallowUnknownFields()
    if decoder.Decode(&c)!=nil||decoder.Decode(new(any))!=io.EOF||!validDeploymentScope(c)||!instanceNamePattern.MatchString(c.Core.InstanceName)||(!c.RuntimeOnly&&len(c.Allowed)==0)||len(c.Allowed)>128{return c,errors.New("invalid candidate deployment")}
    if !c.Core.ValidA2XSlots()||!identity.ValidPrincipalID(c.Core.InstanceID)||!adapter.Lookup(c.Core.AgentType).System()||!filepath.IsAbs(c.Core.Home)||filepath.Clean(c.Core.Home)!=c.Core.Home{return c,errors.New("invalid candidate core binding")}
    for _,binary:=range []string{c.Binary,c.BrokerBinary}{if execution.ValidateAdministratorPath(binary,false)!=nil{return c,errors.New("untrusted candidate binary")}}
    if c.PublicSocket==c.BrokerSocket{return c,errors.New("candidate socket collision")}
    for _,socket:=range []string{c.PublicSocket,c.BrokerSocket}{if !filepath.IsAbs(socket)||filepath.Clean(socket)!=socket||execution.ValidateAdministratorPath(filepath.Dir(socket),true)!=nil{return c,errors.New("unsafe candidate socket directory")}}
    return c,nil
}
func candidateAccounts(accounts []deployment.Account)error{
    seen:=map[uint32]bool{}
    for _,expected:=range accounts{
        account,err:=user.LookupId(strconv.FormatUint(uint64(expected.UID),10));if err!=nil||account.Username!=expected.Name||seen[expected.UID]{return errors.New("candidate account changed")};seen[expected.UID]=true
        token,err:=currentAccountIdentity(account);if err!=nil||token!=expected.Identity||!identity.SystemAccess(identity.Principal{UID:expected.UID,Username:expected.Name}){return errors.New("candidate account is no longer authorized")}
    };return nil
}
func removeCandidateSocket(path string,owner uint32)error{
    info,err:=os.Lstat(path);if os.IsNotExist(err){return nil};if err!=nil{return err}
    if info.Mode()&os.ModeType!=os.ModeSocket||info.Sys().(*syscall.Stat_t).Uid!=owner{return errors.New("unsafe existing candidate socket")}
    conn,err:=net.DialTimeout("unix",path,200*time.Millisecond);if err==nil{conn.Close();return errors.New("candidate socket already active")}
    var operation *net.OpError;if !errors.As(err,&operation)||!errors.Is(err,syscall.ECONNREFUSED){return errors.New("cannot establish stale candidate socket")}
    return os.Remove(path)
}
func candidateReadyFile(path string,present bool)error{
    if !present{if err:=os.Remove(path);err!=nil&&!os.IsNotExist(err){return err};return nil}
    file,err:=os.CreateTemp(filepath.Dir(path),".candidate-ready-");if err!=nil{return err};defer os.Remove(file.Name())
    if _,err=file.Write([]byte("ready\n"));err==nil{err=file.Sync()};closeErr:=file.Close();if err==nil{err=closeErr};if err!=nil{return err};return os.Rename(file.Name(),path)
}
func candidateRuntime(config candidateDeployment)(core.Runtime,uint32,uint32,*user.User,error){return deploymentRuntime(config,true)}
func deploymentRuntime(config candidateDeployment,requireState bool)(core.Runtime,uint32,uint32,*user.User,error){
    policy,err:=execution.LoadIsolatedPolicy(config.Policy);if err!=nil{return core.Runtime{},0,0,nil,err}
    uid,gid,runRoot,profiles,err:=policy.DeploymentProfiles();if err!=nil{return core.Runtime{},0,0,nil,err}
    account,err:=user.LookupId(strconv.FormatUint(uint64(uid),10));if err!=nil{return core.Runtime{},0,0,nil,err}
    if err=candidateAccounts(config.Allowed);err!=nil{return core.Runtime{},0,0,nil,err}
    tasks,err:=policy.DeploymentTasks(config.Tasks);if err!=nil{return core.Runtime{},0,0,nil,err}
    runtimeConfig:=core.Runtime{Core:config.Core,BrokerSocket:config.BrokerSocket,RunRoot:runRoot,Profiles:map[string]core.ExecutionProfile{},Tasks:tasks}
    for _,profile:=range profiles{if profile.Native.Type!=config.Core.AgentType{return core.Runtime{},0,0,nil,errors.New("candidate policy type mismatch")};runtimeConfig.Profiles[profile.Principal]=core.ExecutionProfile{UID:profile.UID,Native:profile.Native,TaskExecutor:profile.TaskExecutor,External:profile.External,History:profile.History}}
    if config.Scope=="production"{if err=verifyProductionPins(config,profiles);err!=nil{return core.Runtime{},0,0,nil,err}}
    var mapping struct{LegacyPrincipalID string `json:"legacyPrincipalId"`;Principals []identity.Principal `json:"principals"`}
    if requireState{if err=readTrustedManagementConfig(filepath.Join(config.Core.Home,"principals.json"),uid,&mapping);err!=nil{return core.Runtime{},0,0,nil,err}}else{mapping.Principals=config.Principals;if len(config.Principals)>0{mapping.LegacyPrincipalID=config.Principals[0].ID}}
    if config.Scope=="production"&&!sameDeploymentPrincipals(mapping.Principals,config.Principals){return core.Runtime{},0,0,nil,errors.New("production principal plan mismatch")}
    ids,uids:=map[string]bool{},map[uint32]bool{}
    for _,principal:=range mapping.Principals{if principal.UID==0||!identity.ValidPrincipalID(principal.ID)||ids[principal.ID]||uids[principal.UID]{return core.Runtime{},0,0,nil,errors.New("invalid candidate principal bindings")};ids[principal.ID]=true;uids[principal.UID]=true}
    if !ids[mapping.LegacyPrincipalID]{return core.Runtime{},0,0,nil,errors.New("candidate legacy principal missing")}
    for _,allowed:=range config.Allowed{found:=false;for _,principal:=range mapping.Principals{if principal.UID==allowed.UID&&principal.Username==allowed.Name{_,found=runtimeConfig.Profiles[principal.ID]}};if !found{return core.Runtime{},0,0,nil,errors.New("candidate principal has no isolated execution profile")}}
    if !requireState{return runtimeConfig,uid,gid,account,nil}
    home,err:=os.Lstat(config.Core.Home);if err!=nil||!home.IsDir()||home.Mode().Perm()!=0700||home.Sys().(*syscall.Stat_t).Uid!=uid{return core.Runtime{},0,0,nil,errors.New("invalid candidate control state")}
    // Never open a legacy state directory under a candidate core.
    for _,name:=range []string{"service-lock.sqlite","scheduler.sqlite","workspace-migration.json"}{if _,e:=os.Lstat(filepath.Join(config.Core.Home,name));!os.IsNotExist(e){return core.Runtime{},0,0,nil,errors.New("candidate refuses legacy state")}}
    return runtimeConfig,uid,gid,account,nil
}
func superviseCandidate(path string)error{
    config,err:=readCandidateDeployment(path);if err!=nil{return err}
    runtimeConfig,uid,gid,account,err:=candidateRuntime(config);if err!=nil{return err}
    if config.RuntimeOnly{return superviseRuntime(path,config,runtimeConfig,uid)}
    if err=removeCandidateSocket(config.BrokerSocket,0);err!=nil{return err}
    if err=removeCandidateSocket(config.PublicSocket,0);err!=nil{return err}
    listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:config.PublicSocket,Net:"unix"});if err!=nil{return err};defer listener.Close()
    if err=os.Chmod(config.PublicSocket,0600);err!=nil{return err}
    access,err:=deployment.OpenSocketAccess(config.PublicSocket,0);if err!=nil{return err}
    inherited,err:=listener.File();if err!=nil{return err};defer inherited.Close()
    snapshot,err:=os.CreateTemp(filepath.Dir(path),".candidate-core-");if err!=nil{return err};defer os.Remove(snapshot.Name());defer snapshot.Close()
    if err=snapshot.Chmod(0600);err!=nil{return err}
    if err=json.NewEncoder(snapshot).Encode(runtimeConfig);err!=nil{return err};if _,err=snapshot.Seek(0,0);err!=nil{return err}
    readyRead,readyWrite,err:=os.Pipe();if err!=nil{return err};defer readyRead.Close();defer readyWrite.Close()
    ctx,cancel:=signal.NotifyContext(context.Background(),syscall.SIGTERM,syscall.SIGINT);defer cancel()
    marker:=filepath.Join(filepath.Dir(path),"ready")
    if err=candidateReadyFile(marker,false);err!=nil{return err}
    broker:=supervisor.Step{Name:"execution-broker",Start:func(ctx context.Context)(supervisor.Child,error){
        args:=[]string{"--policy",config.Policy,"--socket",config.BrokerSocket}
        if adapter.Lookup(config.Core.AgentType).Protocol()==adapter.ThreadProtocol{args=append(args,"--instance-id",config.Core.InstanceID)}
        command:=exec.Command(config.BrokerBinary,args...);command.Env=[]string{"PATH=/usr/bin:/bin"};command.Stderr=os.Stderr
        return supervisor.StartCommand(ctx,command)
    },Ready:func(ctx context.Context)error{
        ticker:=time.NewTicker(50*time.Millisecond);defer ticker.Stop()
        for{conn,e:=net.DialTimeout("unix",config.BrokerSocket,100*time.Millisecond);if e==nil{conn.Close();return nil};select{case <-ctx.Done():return ctx.Err();case <-ticker.C:}}
    }}
    control:=supervisor.Step{Name:"control-core",Start:func(ctx context.Context)(supervisor.Child,error){
        command:=exec.Command(config.Binary,"control-core");command.Env=[]string{"HOME="+account.HomeDir,"USER="+account.Username,"LOGNAME="+account.Username,"PATH=/usr/bin:/bin"};command.Dir=account.HomeDir
        command.SysProcAttr=&syscall.SysProcAttr{Credential:&syscall.Credential{Uid:uid,Gid:gid,Groups:[]uint32{}}};command.ExtraFiles=[]*os.File{inherited,snapshot,readyWrite};command.Stderr=os.Stderr
        child,e:=supervisor.StartCommand(ctx,command);readyWrite.Close();return child,e
    },Ready:func(ctx context.Context)error{
        result:=make(chan error,1);go func(){var value [1]byte;_,e:=io.ReadFull(readyRead,value[:]);if e==nil&&value[0]!=1{e=errors.New("invalid core readiness")};result<-e}()
        select{case e:=<-result:return e;case <-ctx.Done():readyRead.Close();return ctx.Err()}
    }}
    published:=false
    var updates runtimeSchedule
    defer updates.stop()
    var withdraw func()error
    var admission os.FileInfo
    var retryPublication time.Time
    unpublish:=func()error{
        admission=nil
        if withdraw==nil{return nil}
        release:=withdraw;withdraw=nil;return release()
    }
    // An installation may commit admission after the supervisor is ready.
    // Follow that marker without publishing a candidate or a staged service.
    refreshRuntime:=func(verified bool)error{
        if runtime.GOOS!="linux"||config.Scope!="production"||adapter.Lookup(config.Core.AgentType).Text==adapter.NoText{return nil}
        current,e:=os.Lstat(filepath.Join(filepath.Dir(path),"admission.json"))
        if os.IsNotExist(e){return unpublish()}
        if e!=nil{return e}
        if admission!=nil&&os.SameFile(current,admission)&&current.ModTime()==admission.ModTime(){
            if withdraw!=nil||time.Now().Before(retryPublication){return nil}
        }
        if e=unpublish();e!=nil{return e}
        if !verified{
            allowed,e:=deployment.AdmissionReady(path,config.Binary,config.Core.InstanceName)
            if e!=nil||!allowed{return e}
        }
        profiles:=make([]adapter.Profile,0,len(runtimeConfig.Profiles))
        for _,profile:=range runtimeConfig.Profiles{profiles=append(profiles,profile.Native)}
        withdraw,e=agentruntime.PublishRuntime(config.Core.InstanceName,config.Core.InstanceID,uid,profiles)
        // An instance with several distinct native profiles can still serve
        // SSH. Do not guess a profile or stop SSH on a publication failure.
        if e!=nil{
            // An upgrade may temporarily hold the selector lock during startup.
            retryPublication=time.Now().Add(30*time.Second)
            log.Printf("event=runtime-binding-unavailable instance=%s",config.Core.InstanceName)
        }
        admission=current
        return nil
    }
    hooks:=supervisor.Hooks{Publish:func()error{
        allow:=true
        if config.Scope=="production"{var e error;allow,e=deployment.AdmissionReady(path,config.Binary,config.Core.InstanceName);if e!=nil{return e}}
        if allow{
            if err:=access.Allow(ctx,config.Allowed);err!=nil{return err}
            if err:=refreshRuntime(true);err!=nil{return err}
        }
        if err:=candidateReadyFile(marker,true);err!=nil{return err};published=true;return nil
    },Withdraw:func()error{
        runtimeErr:=unpublish()
        cleanup,stop:=context.WithTimeout(context.Background(),5*time.Second);defer stop();aclErr:=access.Deny(cleanup);listener.Close();return errors.Join(runtimeErr,aclErr,candidateReadyFile(marker,false))
    },Refresh:func(ctx context.Context)error{if err:=candidateAccounts(config.Allowed);err!=nil{return err};if !published{return access.Deny(ctx)}
        if config.Scope=="production"{updates.tick(ctx,time.Now(),path,config)}
        return refreshRuntime(false)}}
    err=supervisor.Run(ctx,[]supervisor.Step{broker,control},hooks,supervisor.Options{ReadyTimeout:20*time.Second,StopTimeout:10*time.Second,RefreshInterval:2*time.Second})
    if errors.Is(err,context.Canceled){return nil};return err
}
