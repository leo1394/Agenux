package main

import (
    "agenux-cli/internal/execution"
    "agenux-cli/internal/deployment"
    "context"
    "os/signal"
    "bytes"
    "errors"
    "fmt"
    "io"
    "net"
    "os"
    "path/filepath"
    "regexp"
    "strings"
    "syscall"

    "gopkg.in/yaml.v3"
)

var version = "1.0.10"
var versionDate = "2026-12-23"
const repositoryURL = "https://github.com/leo1394/agenux"

type manifest struct {
    Type string `yaml:"type" json:"type"`
    Executable string `yaml:"executable" json:"executable"`
    Args []string `yaml:"args" json:"args"`
    Sandbox string `yaml:"sandbox" json:"sandbox"`
    Image string `yaml:"image" json:"image,omitempty"`
    Network string `yaml:"network" json:"network,omitempty"`
    Secrets []string `yaml:"secrets" json:"secrets,omitempty"`
}

var identifier=regexp.MustCompile("^[a-z][a-z0-9-]{0,23}$")
var envName=regexp.MustCompile("^[A-Z][A-Z0-9_]*$")

func load(path string)(manifest,error){
    var m manifest
    data,err:=os.ReadFile(path)
    if err!=nil{return m,err}
    d:=yaml.NewDecoder(bytes.NewReader(data));d.KnownFields(true)
    if err=d.Decode(&m);err!=nil{return m,err}
    var extra any
    if d.Decode(&extra)!=io.EOF{return m,errors.New("expected one harness manifest")}
    if !identifier.MatchString(m.Type)||m.Type=="pi"||m.Type=="codex"||m.Executable==""{return m,errors.New("invalid ACP type or executable")}
    if m.Sandbox=="docker" {
        if strings.HasPrefix(m.Image,"-")||!regexp.MustCompile("^.+@sha256:[a-f0-9]{64}$").MatchString(m.Image){return m,errors.New("docker image must be pinned by digest")}
        if m.Network==""{m.Network="none"}
        if m.Network!="none" && m.Network!="bridge"{return m,errors.New("unsupported container network")}
        for _,key:=range m.Secrets {if !envName.MatchString(key){return m,errors.New("invalid secret reference")}}
    }else if m.Sandbox!="local"||m.Image!=""||m.Network!=""||len(m.Secrets)>0{return m,errors.New("specify local or docker sandbox")}
    return m,nil
}

func run(args []string)error{
    self,err:=os.Executable();if err!=nil{return err}
    args,err=commandArgs(args);if err!=nil{return err}
    if len(args)==0{return nil}
    if args[0]=="plugins"||args[0]=="skill"{return pluginCommand(self,args[1:],os.Stdout,args[0]=="skill")}
    if args[0]=="plugin-worker"{return pluginWorker(args[1:])}
    if args[0]=="console"{return runConsole(args[1:])}
    if args[0]=="consumer"{
        if len(args)>=2{
            switch args[1]{
            case "bind","status","rebind","migrate","refresh","unbind","restart":return consumerLifecycle(args[1],args[2:])
            }
        }
        if len(args)==2&&args[1]=="pool-worker"{return consumerPoolWorker()}
        if len(args)>=2&&args[1]=="init"{return initConsumerPool(args[2:])}
        if len(args)>=2&&args[1]=="start"{return startConsumerPool(self,args[2:])}
        if len(args)==4&&args[1]=="headless-worker"{return execution.HeadlessWorker(args[2],args[3])}
        if len(args)==3&&args[1]=="codex-worker"{return execution.CodexWorker(args[2])}
        if len(args)==4&&args[1]=="router"&&args[2]=="--config"{return serveConsumerRouter(args[3])}
        if len(args)!=4 || args[1]!="serve" || args[2]!="--config"{return errors.New("see agenux consumer --help")}
        return serveConsumer(args[3])
    }
    if args[0]=="init"||args[0]=="instance"||args[0]=="https"||args[0]=="service"&&len(args)==3&&args[1]=="start"&&args[2]=="--all"||args[0]=="doctor"&&systemInstall(self){
        return deployHost(self,args)
    }
    if handled,e:=dispatchUserInstance(args);handled{return e}
    if args[0]=="upgrade"{return upgradeCLI(self,args[1:])}
    if args[0]=="runtime" {
        if args[1]!="install"{return managedRuntimeCommand(args[1:],os.Stdout)}
        return installRuntime(self,args[2:])
    }
    if args[0]=="mfa-state-worker"{if len(args)!=2{return errMFAAdmin};return runMFAStateWorker(args[1],os.Stdin,os.Stdout)}
    if args[0]=="installation"{ctx,cancel:=signal.NotifyContext(context.Background(),syscall.SIGINT,syscall.SIGTERM);defer cancel();return deployment.RunProductionInstall(ctx,args[1:],os.Stdout)}
    if args[0]=="deployment-helper"{return deploymentHelper(args[1:])}
    if args[0]=="deployment"{return productionDeploymentCommand(args[1:],os.Stdout)}
    if args[0]=="service-stdio"{if len(args)!=3||args[1]!="--socket"{return errors.New("usage: agenux service-stdio --socket ABS")};return candidateStdio(args[2],os.Stdin,os.Stdout)}
    if args[0]=="candidate-deployment"{return candidateDeploymentCommand(args[1:],os.Stdout)}
    if args[0]=="candidate-stdio"{if len(args)!=3||args[1]!="--socket"{return errors.New("usage: agenux candidate-stdio --socket ABS")};return candidateStdio(args[2],os.Stdin,os.Stdout)}
    if args[0]=="supervise"{if len(args)!=3||args[1]!="--config"{return errors.New("usage: agenux supervise --config ABS")};return superviseCandidate(args[2])}
    if args[0]=="core-candidate"||args[0]=="control-core"{if len(args)!=1{return errors.New("invalid candidate core arguments")};return coreCandidate()}
    if args[0]=="session"{return sessionCommand(args[1:])}
    if args[0]=="agent"{return nativeAgent(args[1:])}
    if args[0]=="mfa"{
        if len(args)!=2{return errors.New("usage: agenux mfa enroll | status | rotate")}
        switch args[1]{case "status":return mfaStatus(os.Stdout);case "enroll","rotate":return mfaAdmin(args[1]);case "--help","-h":fmt.Println("Usage: agenux mfa enroll | status | rotate");return nil;default:return errors.New("usage: agenux mfa enroll | status | rotate")}
    }
    if args[0]=="discover"{if len(args)!=1{return errors.New("usage: agenux discover")};return discover()}
    if args[0]=="discovery-serve"{if len(args)!=1{return errors.New("invalid discovery arguments")};return serveDiscovery()}
    if args[0]=="instances"{
        accessible:=false;for _,arg:=range args[1:]{if arg=="--accessible"{accessible=true}}
        if accessible{if len(args)!=3||!((args[1]=="--json"&&args[2]=="--accessible")||(args[2]=="--json"&&args[1]=="--accessible")){return errors.New("usage: agenux instances --json --accessible")};return discover()}
    }
    if args[0]=="instances"{return instanceInventory(args[1:],os.Stdout)}
    if len(args)==2&&args[0]=="service"&&args[1]=="status"{name:=os.Getenv("AGENUX_INSTANCE");if name==""{name="default"};return hostManagementReader().status(name,os.Stdout)}
    if len(args)>=2&&args[0]=="service"&&(args[1]=="stop"||args[1]=="restart"||args[1]=="start"&&len(args)==2){return lifecycleCommand(args[1:],os.Stdout)}
    if len(args)>=2&&args[0]=="service"&&args[1]=="logs"{return serviceLogs(args[2:])}
    if args[0]=="ingress"{return ingress(args[1:])}
    if args[0]=="acp-worker"{return worker()}
    if args[0]=="acp-task"{return acpTask(args[1:],os.Stdin,os.Stdout)}
    if args[0]=="stdio" {
        home:=os.Getenv("AGENUX_HOME");if home==""{dir,e:=os.UserHomeDir();if e!=nil{return e};home=filepath.Join(dir,".agenux")}
        socket:=filepath.Join(home,"service.sock")
        if len(args)>1{if len(args)!=3||args[1]!="--socket"||!filepath.IsAbs(args[2]){return errors.New("usage: agenux stdio [--socket ABS]")};socket=args[2]}
        conn,e:=net.DialUnix("unix",nil,&net.UnixAddr{Name:socket,Net:"unix"});if e!=nil{return e};defer conn.Close()
        go func(){_,_=io.Copy(conn,os.Stdin);_=conn.CloseWrite()}()
        _,e=io.Copy(os.Stdout,conn);return e
    }
    if args[0]=="service"{return errors.New(serviceHelp)}
    if args[0]=="doctor"{return localDoctor(args[1:],os.Stdout)}
    if args[0]=="serve"{return errors.New("legacy serve is unavailable; use agenux instance create for A2X or agenux consumer start for HTTPS")}
    return fmt.Errorf("unknown command %q; see agenux --help",args[0])
}

func main(){if err:=run(os.Args[1:]);err!=nil{var native *nativeAgentExit;if errors.As(err,&native){os.Exit(native.code)};fmt.Fprintln(os.Stderr,err);os.Exit(1)}}
