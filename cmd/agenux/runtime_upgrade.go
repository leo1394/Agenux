package main

import (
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

func requestedPiVersion(file,explicit string)(string,error){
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
        case line=="pi-agent":constraint="latest"
        case strings.HasPrefix(line,"pi-agent==")&&len(line)>len("pi-agent=="):constraint=strings.TrimPrefix(line,"pi-agent==")
        default:return "",errors.New("expected pi-agent or pi-agent==X.Y.Z")
        }
    }
    if constraint==""{return "",errors.New("missing pi-agent requirement")}
    if explicit!=""{
        if constraint!="latest"&&explicit!=constraint{return "",fmt.Errorf("requested Pi %s conflicts with %s",explicit,constraint)}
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
    if flags.NArg()!=0||*agent!=""&&*agent!="pi"&&*agent!="opencode"{return errors.New("expected pi or opencode")}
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
    case "upgrade":
        if *agent=="opencode"{
            if requirements!=""{return errors.New("OpenCode accepts --version for a pinned release")}
            ctx,cancel:=context.WithTimeout(context.Background(),10*time.Minute);defer cancel()
            if err=r.UpgradeOpenCode(ctx,version,check);err!=nil{return err};break
        }
        if requirements==""{requirements=filepath.Join(filepath.Dir(cfg.Binary),"..","libexec","agenux","requirements.txt")}
        wanted,err:=requestedPiVersion(requirements,version);if err!=nil{return err}
        ctx,stop:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM);defer stop()
        ctx,cancel:=context.WithTimeout(ctx,10*time.Minute);defer cancel()
        resolved,err:=execution.ResolvePiVersion(ctx,wanted);if err!=nil{return err}
        if err=r.Upgrade(ctx,resolved,check);err!=nil{return err}
        if check{fmt.Fprintf(out,"Pi %s passed compatibility checks.\n",resolved)}
    case "rollback":if err=r.Rollback();err!=nil{return err}
    case "status":
    default:return errors.New("unknown managed runtime operation")
    }
    status,err:=r.Status();if err!=nil{return err}
    return json.NewEncoder(out).Encode(status)
}
