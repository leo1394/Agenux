package main

import (
    "agenux-cli/internal/adapter"
    "context"
    "encoding/json"
    "errors"
    "flag"
    "fmt"
    "io"
    "os"
    "os/signal"
    "path/filepath"
    "strings"
    "syscall"
    "time"

    "agenux-cli/internal/execution"
)

func requestedVersion(file,explicit,requirement string)(string,error){
    if requirement==""{return "",errors.New("missing adapter requirement")}
    raw,err:=os.ReadFile(file)
    if err!=nil{return "",err}
    section:="";constraint:=""
    for _,line:=range strings.Split(string(raw),"\n"){
        line=strings.TrimSpace(line)
        if line==""||strings.HasPrefix(line,"#"){continue}
        if strings.HasPrefix(line,"["){section=line;continue}
        if section=="[skills]"||section=="[plugins]"||(section==""&&strings.HasPrefix(line,"skill ")){continue}
        if constraint!=""||section!=""&&section!="[agent]"{return "",errors.New("invalid agent requirements")}
        switch{
        case line==requirement:constraint="latest"
        case strings.HasPrefix(line,requirement+"==")&&len(line)>len(requirement+"=="):constraint=strings.TrimPrefix(line,requirement+"==")
        default:return "",fmt.Errorf("expected %s or %s==X.Y.Z",requirement,requirement)
        }
    }
    if constraint==""{return "",fmt.Errorf("missing %s requirement",requirement)}
    if explicit!=""{
        if constraint!="latest"&&explicit!=constraint{return "",fmt.Errorf("requested %s %s conflicts with %s",requirement,explicit,constraint)}
        return explicit,nil
    }
    return constraint,nil
}
func managedRuntimeCommand(args []string,out io.Writer)error{
    action:=args[0];flags:=flag.NewFlagSet("runtime "+action,flag.ContinueOnError)
    agent:=flags.String("agent","","managed agent")
    var version,requirements string;var check bool
    if action=="upgrade"{
        flags.StringVar(&version,"version","","exact stable agent version")
        flags.StringVar(&requirements,"r","","agent requirements file")
        flags.BoolVar(&check,"check",false,"verify compatibility without activating")
    }
    if err:=flags.Parse(args[1:]);errors.Is(err,flag.ErrHelp){return nil}else if err!=nil{return err}
    if action=="auto"&&(flags.NArg()!=1||flags.Arg(0)!="on"&&flags.Arg(0)!="off"){return errors.New("usage: agenux runtime auto on|off")}
    if action!="auto"&&flags.NArg()!=0||*agent!=""&&!adapter.Lookup(*agent).System(){return errors.New("unsupported managed agent")}
    if os.Geteuid()!=0{return errors.New("use sudo to access the managed instance runtime")}
    name:=os.Getenv("AGENUX_INSTANCE");if name==""{name="default"}
    base,_,_,err:=hostManagementReader().paths(name);if err!=nil{return err}
    cfg,err:=readCandidateDeployment(filepath.Join(base,"config.json"));if err!=nil{return err}
    if *agent==""{*agent=cfg.Core.AgentType}
    if cfg.Scope!="production"||cfg.Core.InstanceName!=name||cfg.Core.AgentType!=*agent{return errors.New("selected instance is not a matching production service")}
    policy,err:=execution.LoadIsolatedPolicy(cfg.Policy);if err!=nil{return err}
    _,_,_,profiles,err:=policy.DeploymentProfiles();if err!=nil{return err}
    if err=verifyProductionPins(cfg,profiles);err!=nil{return err}
    r,err:=policy.ManagedRuntime(*agent);if err!=nil{return err}
    switch action{
    case "auto":if err=r.SetAutoUpgrade(flags.Arg(0)=="on");err!=nil{return err}
    case "upgrade":
        if adapter.Lookup(*agent).ExecutableRuntime(){
            if requirements!=""{return errors.New("binary runtime accepts --version for a pinned release")}
            ctx,cancel:=context.WithTimeout(context.Background(),10*time.Minute);defer cancel()
            if err=r.UpgradeBinary(ctx,version,check);err!=nil{return err};break
        }
        if requirements==""{requirements=filepath.Join(filepath.Dir(cfg.Binary),"..","libexec","agenux","requirements.txt")}
        wanted,err:=requestedVersion(requirements,version,adapter.Lookup(*agent).Package.Requirement);if err!=nil{return err}
        ctx,stop:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM);defer stop()
        ctx,cancel:=context.WithTimeout(ctx,10*time.Minute);defer cancel()
        resolved,err:=adapter.Lookup(*agent).Package.Resolve(ctx,wanted);if err!=nil{return err}
        if wanted=="latest"{err=r.Upgrade(ctx,resolved,check)}else{err=r.UpgradeBridgePinned(ctx,resolved,check)};if err!=nil{return err}
        if check{fmt.Fprintf(out,"Pi %s passed compatibility checks.\n",resolved)}
    case "rollback":if err=r.Rollback();err!=nil{return err}
    case "status":
    default:return errors.New("unknown managed runtime operation")
    }
    status,err:=r.Status();if err!=nil{return err}
    return json.NewEncoder(out).Encode(status)
}
