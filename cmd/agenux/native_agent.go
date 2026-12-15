package main

import (
    "errors"
    "encoding/json"
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/execution"
    "fmt"
    "io"
    "os"
    "os/exec"
    "os/signal"
    "os/user"
    "path/filepath"
    "strconv"
    "strings"
    "syscall"
)

type nativeManagementConfig struct {
    discoveryConfig
    Home string `json:"home"`
    Runtime string `json:"runtime"`
    Bun string `json:"bun"`
    PiEntry string `json:"pi_entry"`
    PiConfigDir string `json:"pi_config_dir"`
    AgentExecutable string `json:"agent_executable"`
}
type nativeAgentContext struct{production *candidateDeployment;config *nativeManagementConfig;account *user.User;home string}
type nativeAgentPlan struct{executable string;args,environment []string;directory string;credential *syscall.Credential;release func()}
func managementContext(reader managementReader,name string)(nativeAgentContext,error){
    var result nativeAgentContext
    base,_,_,err:=reader.paths(name);if err!=nil{return result,err}
    var header struct{Scope string};headerErr:=readTrustedManagementConfig(filepath.Join(base,"config.json"),reader.owner,&header)
    if headerErr==nil&&header.Scope=="production"{
        deployment,e:=readCandidateDeployment(filepath.Join(base,"config.json"));if e!=nil{return result,e};if deployment.Core.InstanceName!=name{return result,errors.New("system instance name mismatch")};_,uid,_,account,e:=deploymentRuntime(deployment,true);if e!=nil{return result,e};if uid==0{return result,errors.New("root control identity refused")};result.production=&deployment;result.account=account;result.home=deployment.Core.Home;result.config=&nativeManagementConfig{discoveryConfig:discoveryConfig{Agent:deployment.Core.AgentType,ServiceUser:account.Username,MFA:true,Transport:"subsystem"},Home:deployment.Core.Home};return result,nil
    }
    var c nativeManagementConfig
    if err=readTrustedManagementConfig(filepath.Join(base,"config.json"),reader.owner,&c);err==nil{
        result.account,err=user.Lookup(c.ServiceUser);if err!=nil{return result,errors.New("service account unavailable")}
        result.config=&c;result.home=c.Home
    }else if os.IsNotExist(err){
        if name!="default"{return result,errors.New("named Agent instance is not registered")}
        if os.Geteuid()==0&&os.Getenv("SUDO_USER")!=""{result.account,err=user.Lookup(os.Getenv("SUDO_USER"))}else{result.account,err=user.LookupId(strconv.Itoa(os.Geteuid()))}
        if err!=nil{return result,errors.New("local account unavailable")}
        result.home=os.Getenv("AGENUX_HOME")
        if result.home==""{result.home=filepath.Join(result.account.HomeDir,".agenux");if name!="default"{result.home=filepath.Join(result.account.HomeDir,".local","share","agenux-instances",name,"state")}}
    }else{return result,err}
    if !filepath.IsAbs(result.home)||filepath.Clean(result.home)!=result.home{return result,errors.New("invalid Agent state directory")}
    return result,nil
}
func nativeExecutable(name,path string)(string,error){
    if filepath.IsAbs(name){return name,nil}
    if strings.ContainsAny(name,"/\\")||name==""{return "",errors.New("invalid native Agent executable")}
    for _,dir:=range filepath.SplitList(path){
        // Never resolve root-launched programs from the caller's current directory.
        if !filepath.IsAbs(dir){continue}
        candidate:=filepath.Join(dir,name);st,err:=os.Stat(candidate)
        if err==nil&&st.Mode().IsRegular()&&st.Mode().Perm()&0111!=0{return candidate,nil}
    }
    return "",errors.New("native Agent executable is not installed: "+name)
}
func replaceNativeEnvironment(environment []string,values map[string]string)[]string{
    result:=make([]string,0,len(environment)+len(values));seen:=map[string]bool{}
    for _,entry:=range environment{key,_,ok:=strings.Cut(entry,"=");if !ok||seen[key]{continue};seen[key]=true;if value,ok:=values[key];ok{result=append(result,key+"="+value)}else{result=append(result,entry)}}
    for key,value:=range values{if !seen[key]{result=append(result,key+"="+value)}};return result
}
func planNativeAgent(c nativeAgentContext,args,environment []string,euid int,runtimeDir string)(nativeAgentPlan,error){
    var plan nativeAgentPlan
    if c.account==nil{return plan,errors.New("native Agent account unavailable")}
    uid,err:=strconv.ParseUint(c.account.Uid,10,32);if err!=nil{return plan,err};gid,err:=strconv.ParseUint(c.account.Gid,10,32);if err!=nil{return plan,err}
    if uid==0{return plan,errors.New("Native Agent requires a non-root account")}
    if euid!=0&&uint64(euid)!=uid{return plan,errors.New("Use the service account or sudo")}
    if !filepath.IsAbs(c.account.HomeDir)||!filepath.IsAbs(c.home){return plan,errors.New("invalid native Agent home")}
    path:="";for _,entry:=range environment{if strings.HasPrefix(entry,"PATH="){path=strings.TrimPrefix(entry,"PATH=");break}}
    path=filepath.Join(c.account.HomeDir,".local","bin")+string(os.PathListSeparator)+path
    values:=map[string]string{"HOME":c.account.HomeDir,"USER":c.account.Username,"LOGNAME":c.account.Username,"AGENUX_HOME":c.home,"PATH":path}
    kind:="pi";if c.config!=nil&&c.config.Agent!=""{kind=c.config.Agent}
    command:="";var prefix []string
    switch kind{
    case "pi":
        command="bun";entry:=filepath.Join(runtimeDir,"node_modules","@earendil-works","pi-coding-agent","dist","bundle","cli.js")
        if c.config!=nil{
            if c.config.Bun!=""{if !filepath.IsAbs(c.config.Bun){return plan,errors.New("invalid saved Bun executable")};command=c.config.Bun}
            if c.config.Runtime!=""{if !filepath.IsAbs(c.config.Runtime){return plan,errors.New("invalid saved runtime")};entry=filepath.Join(c.config.Runtime,"node_modules","@earendil-works","pi-coding-agent","dist","bundle","cli.js")}
            if c.config.PiEntry!=""{entry=c.config.PiEntry}
            if c.config.PiConfigDir!=""{if !filepath.IsAbs(c.config.PiConfigDir){return plan,errors.New("invalid Pi configuration directory")};values["PI_CODING_AGENT_DIR"]=c.config.PiConfigDir}
        }
        if !filepath.IsAbs(entry){return plan,errors.New("invalid Pi entry")};prefix=[]string{entry}
    default:
        def:=adapter.Lookup(kind)
        if !def.System(){return plan,errors.New("This instance has no supported native Agent configuration interface")}
        command=kind;if def.TerminalOnly(){command=def.CLI.Command}
        if c.config!=nil&&c.config.AgentExecutable!=""{if !filepath.IsAbs(c.config.AgentExecutable){return plan,errors.New("invalid saved Agent executable")};command=c.config.AgentExecutable}
    }
    plan.executable,err=nativeExecutable(command,path);if err!=nil{return plan,err}
    if len(args)>0&&args[0]=="--"{args=args[1:]}
    plan.args=append(prefix,adapter.Lookup(kind).ConfigurationArgs(args)...);plan.environment=adapter.Lookup(kind).LaunchEnvironment(replaceNativeEnvironment(environment,values));plan.directory=c.account.HomeDir
    if euid==0{
        groups,err:=c.account.GroupIds();if err!=nil{return plan,errors.New("native Agent account groups unavailable")}
        credential:=&syscall.Credential{Uid:uint32(uid),Gid:uint32(gid),Groups:[]uint32{}}
        for _,group:=range groups{value,e:=strconv.ParseUint(group,10,32);if e!=nil{return plan,e};credential.Groups=append(credential.Groups,uint32(value))}
        plan.credential=credential
    }
    return plan,nil
}
type nativeAgentExit struct{code int}
func(e *nativeAgentExit)Error()string{return fmt.Sprintf("Native Agent exited with status %d",e.code)}
func executeNativeAgent(plan nativeAgentPlan,in io.Reader,out,stderr io.Writer)error{
    signals:=make(chan os.Signal,4);signal.Notify(signals,syscall.SIGINT,syscall.SIGTERM,syscall.SIGHUP);defer signal.Stop(signals)
    return runNativeAgent(plan,in,out,stderr,signals)
}
func runNativeAgent(plan nativeAgentPlan,in io.Reader,out,stderr io.Writer,signals <-chan os.Signal)error{
    command:=exec.Command(plan.executable,plan.args...);command.Env=plan.environment;command.Dir=plan.directory
    command.Stdin=in;command.Stdout=out;command.Stderr=stderr
    if plan.credential!=nil{command.SysProcAttr=&syscall.SysProcAttr{Credential:plan.credential}}
    if err:=command.Start();err!=nil{return err}
    done:=make(chan error,1);go func(){done<-command.Wait()}()
    for{select{
    case sig:=<-signals:_=command.Process.Signal(sig)
    case err:=<-done:
        if err==nil{return nil};var exit *exec.ExitError
        if errors.As(err,&exit){code:=exit.ExitCode();if code<1{code=1};return &nativeAgentExit{code}}
        return err
    }}
}
func nativeAgent(args []string)error{
    if len(args)==1&&(args[0]=="--help"||args[0]=="-h"){fmt.Println("Usage: agenux [--instance NAME] agent [-- AGENT_ARGS...]");return nil}
    name:=os.Getenv("AGENUX_INSTANCE");if name==""{name="default"}
    c,err:=managementContext(hostManagementReader(),name);if err!=nil{return err}
    if c.production!=nil{plan,e:=productionNativeAgent(*c.production,args);if e!=nil{return e};defer plan.release();return executeNativeAgent(plan,os.Stdin,os.Stdout,os.Stderr)}
    selectedRuntime:=""
    if c.config==nil||c.config.Agent==""||c.config.Agent=="pi"{
        if c.config!=nil&&c.config.Runtime!=""{selectedRuntime=c.config.Runtime}else if c.config==nil||c.config.PiEntry==""{
            entry:=filepath.Join(c.home,"runtime","pi","node_modules",".bin","pi")
            if resolved,e:=filepath.EvalSymlinks(entry);e==nil {
                if c.config==nil{c.config=&nativeManagementConfig{}}
                c.config.PiEntry=resolved
            }else{
                self,e:=os.Executable();if e!=nil{return e};script,e:=runtimeDir(self);if e!=nil{return e};selectedRuntime=filepath.Dir(script)
            }
        }
    }
    plan,err:=planNativeAgent(c,args,os.Environ(),os.Geteuid(),selectedRuntime);if err!=nil{return err}
    if c.config!=nil && c.config.PiEntry!="" && len(plan.args)>0 && c.config.PiEntry==plan.args[0] && os.Geteuid()!=0 {
        data,e:=os.ReadFile(filepath.Join(c.home,"skills.json"))
        if e==nil{
            var paths []string
            if e=json.Unmarshal(data,&paths);e!=nil{return fmt.Errorf("read installed skills: %w",e)}
            prefix:=[]string{plan.args[0]}
            for _,path:=range paths{prefix=append(prefix,"--skill",path)}
            plan.args=append(prefix,plan.args[1:]...)
        }else if !os.IsNotExist(e){return e}
    }
    return executeNativeAgent(plan,os.Stdin,os.Stdout,os.Stderr)
}

func productionNativeAgent(config candidateDeployment,args []string)(nativeAgentPlan,error){
    empty:=nativeAgentPlan{};if os.Geteuid()!=0{return empty,errors.New("Use sudo to configure the isolated execution account")}
    uid,e:=strconv.ParseUint(os.Getenv("SUDO_UID"),10,32);if e!=nil||uid==0{return empty,errors.New("Original authenticated administrator identity required")}
    principal:="";for _,allowed:=range config.Allowed{if allowed.UID==uint32(uid){for _,p:=range config.Principals{if p.UID==allowed.UID&&p.Username==allowed.Name{principal=p.ID}}}};if principal==""{return empty,errors.New("No execution profile for invoking administrator")}
    policy,e:=execution.LoadIsolatedPolicy(config.Policy);if e!=nil{return empty,e};_,_,_,profiles,e:=policy.DeploymentProfiles();if e!=nil{return empty,e};if e=verifyProductionPins(config,profiles);e!=nil{return empty,e}
    for _,profile:=range profiles{if profile.Principal!=principal{continue};n:=profile.Native;if n.Type!=config.Core.AgentType{return empty,execution.ErrIsolation};exe,prefix,release,e:=policy.ConfigurationRuntime(principal);if e!=nil{return empty,e};if len(args)>0&&args[0]=="--"{args=args[1:]};return nativeAgentPlan{executable:exe,release:release,args:append(prefix,adapter.Lookup(n.Type).ConfigurationArgs(args)...),environment:adapter.Lookup(n.Type).LaunchEnvironment(n.Environment),directory:profile.Home,credential:&syscall.Credential{Uid:profile.UID,Gid:profile.GID,Groups:[]uint32{},NoSetGroups:false}},nil};return empty,errors.New("Execution profile unavailable")
}
