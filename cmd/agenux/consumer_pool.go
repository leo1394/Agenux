package main

import (
    security "agenux-cli/consumersecurity"
    "agenux-cli/internal/core"
    agentruntime "agenux-cli/internal/runtime"
    consumerhttp "agenux-cli/internal/transport/https"
    "context"
    _ "embed"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "os/signal"
    "path/filepath"
    "syscall"
    "time"
)

// One instance, one resource policy, independent copies. Heterogeneous
// pools retain the explicit serve/router configuration.
type poolConfig struct{
    poolSettings
    security.Service
    consumerhttp.Config
}

type poolSettings struct{
    workerSettings
    Replicas int
    Tags string
}

// The child pipe has no fields for issuer credentials or public addresses.
type routedWorker struct{
    workerSettings
    Route *consumerhttp.ServiceRoute
    AuthorizationEvents bool
}

func(w routedWorker)config()consumerConfig{
    return consumerConfig{workerSettings:w.workerSettings,Config:consumerhttp.Config{Route:w.Route,AuthorizationEvents:w.AuthorizationEvents}}
}

type poolMember struct{
    Consumer routedWorker
    InstanceID string
}

//go:embed resource.example.json
var poolExample string

//go:embed gateway.example.json
var gatewayExample string

func gatewayPath(path string)string{return filepath.Join(filepath.Dir(path),"gateway.json")}

func gatewayDefaults(s *security.Service,c *consumerhttp.Config,dir string){
    if s.Listen==""{s.Listen="127.0.0.1:19462"}
    if c.Issuer==""{c.Issuer=s.Origin}
    if c.Audience==""{c.Audience="agenux"}
    if c.IntrospectionSocket==""&&c.IntrospectionURL==""{c.IntrospectionSocket=filepath.Join(dir,"introspect.sock")}
}

func poolPath(args []string)(string,error){
    if len(args)==2&&args[0]=="--config"&&args[1]!=""{return filepath.Abs(args[1])}
    if len(args)!=0{return "",errors.New("usage: agenux consumer init|start [--config FILE]")}
    dir,err:=os.UserConfigDir();if err!=nil{return "",err}
    return filepath.Join(dir,"agenux","resource.json"),nil
}

func initConsumerPool(args []string)error{
    path,err:=poolPath(args);if err!=nil{return err}
    gateway:=gatewayPath(path)
    if path==gateway{return errors.New("gateway.json is reserved for the platform")}
    if err=os.MkdirAll(filepath.Dir(path),0700);err!=nil{return err}
    if err=writeTemplate(path,poolExample);err!=nil{return err}
    if err=writeTemplate(gateway,gatewayExample);err!=nil{
        os.Remove(path)
        return err
    }
    fmt.Printf("Created %s and %s\nSet the public URL and Console credentials in gateway.json. Set Runtime and Tags in the service file.\n",gateway,path)
    return nil
}

func writeTemplate(path,data string)error{
    f,err:=os.OpenFile(path,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600)
    if err!=nil{return err}
    _,err=f.WriteString(data)
    if e:=f.Close();err==nil{err=e}
    if err!=nil{os.Remove(path)}
    return err
}

func readPool(path string)(poolConfig,error){
    var p poolConfig
    p.Replicas=1
    p.MaxConcurrent=2
    p.Limits.HTTPSSlotMode=core.SlotMultiplexed
    if path==gatewayPath(path){return p,errors.New("expected a service configuration, not gateway.json")}
    if err:=security.ReadConfig(path,&p.poolSettings);err!=nil{return p,err}
    var platform struct{
        security.Service
        consumerhttp.Config
    }
    if err:=security.ReadConfig(gatewayPath(path),&platform);err!=nil{return p,fmt.Errorf("gateway.json: %w",err)}
    p.Service,p.Config=platform.Service,platform.Config
    return validatePoolSettings(path,p)
}

func validatePoolSettings(path string,p poolConfig)(poolConfig,error){
    if p.RouterEnabled!=nil&&!*p.RouterEnabled{return p,errors.New("direct mode uses consumer serve --config FILE")}
    if p.Route!=nil{return p,errors.New("consumer start derives Route automatically; use consumer serve for a separate worker")}
    if p.Applications!=nil{return p,errors.New("assign AgentTags in Console instead of Applications")}
    if err:=consumerhttp.ValidateServiceTags(p.Tags);err!=nil{return p,err}
    if p.Replicas<1||p.Replicas>64{return p,errors.New("Replicas must be between 1 and 64")}
    if p.MaxConcurrent<1||p.MaxConcurrent>256{return p,errors.New("MaxConcurrent must be between 1 and 256 per Consumer")}
    if !agentruntime.RuntimeNameOK(p.Runtime.Instance){return p,errors.New("set Runtime.Instance to a registered instance name")}
    dir:=filepath.Dir(path)
    if p.StateDir==""{p.StateDir=filepath.Join(dir,"consumer-state")}
    if !filepath.IsAbs(p.StateDir)||filepath.Clean(p.StateDir)!=p.StateDir||p.StateDir=="/"{return p,errors.New("expected an absolute StateDir")}
    gatewayDefaults(&p.Service,&p.Config,dir)
    if p.Limits.Scheduler==nil{
        p.Limits.Scheduler=&core.Schedule{MaxPending:64,MaxPendingBytes:128<<20,QueueSeconds:30,SuspendOnToolWait:true}
    }
    return p,nil
}

func(p poolConfig)plan(b agentruntime.RuntimeBinding)(consumerhttp.RouterConfig,[]poolMember){
    r:=consumerhttp.RouterConfig{Config:p.Config,Directory:p.StateDir+"-routes",Default:b.Name}
    var workers []poolMember
    for i:=1;i<=p.Replicas;i++{
        suffix:=""
        if i>1{suffix=fmt.Sprintf("-%d",i)}
        id:=b.Name+suffix
        c:=routedWorker{workerSettings:p.workerSettings}
        c.AuthorizationEvents=p.AuthorizationEvents
        c.StateDir+=suffix
        c.Route=&consumerhttp.ServiceRoute{ID:id,Directory:r.Directory,Tags:p.Tags}
        r.Services=append(r.Services,consumerhttp.Registration{ID:id,Name:id,AgentType:b.Agent,InstanceID:b.ID,StateDir:c.StateDir,Tags:p.Tags})
        workers=append(workers,poolMember{c,b.ID})
    }
    return r,workers
}

// A router must never adopt a standalone state directory.
func checkPoolState(root string)error{
    if _,err:=os.Lstat(root);os.IsNotExist(err){return nil}else if err!=nil{return err}
    real,err:=filepath.EvalSymlinks(root)
    if err!=nil||real!=root{return core.ErrConfig}
    if _,err=os.Lstat(filepath.Join(root,"consumer-route.json"));err==nil{return nil}else if !os.IsNotExist(err){return err}
    entries,err:=os.ReadDir(root)
    if err!=nil{return err}
    if len(entries)>0{return fmt.Errorf("unrouted StateDir %s is not empty: use a new directory",root)}
    return nil
}

func startConsumerPool(self string,args []string)error{
    path,err:=poolPath(args);if err!=nil{return err}
    if os.Geteuid()==0{return errors.New("run consumer start as the dedicated unprivileged service user")}
    if _,err=os.Lstat(path);os.IsNotExist(err){return fmt.Errorf("missing %s: run consumer init with the same configuration path first",path)}
    p,err:=readPool(path);if err!=nil{return fmt.Errorf("consumer config %s: %w",path,err)}
    if len(p.Secret)<32{
        return errors.New("set the Console resource secret in gateway.json")
    }
    b,err:=agentruntime.LookupRuntime(p.Runtime.Instance);if err!=nil{return err}
    r,workers:=p.plan(b)
    for _,w:=range workers{
        if err=checkPoolState(w.Consumer.StateDir);err!=nil{return err}
    }
    syscall.Umask(0077)
    if err=os.MkdirAll(r.Directory,0700);err!=nil{return err}
    handler,err:=consumerhttp.NewRouter(r,p.Origin);if err!=nil{return err}
    defer handler.Close()

    ctx,stop:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM)
    defer stop()
    ctx,cancel:=context.WithCancel(ctx)
    exits:=make(chan error,len(workers))
    started:=0
    defer func(){
        cancel()
        for ;started>0;started--{<-exits}
    }()
    for _,w:=range workers{
        ready,e:=startPoolMember(ctx,self,w,exits)
        if e!=nil{return e}
        started++
        select{
        case <-ctx.Done():return nil
        case err=<-exits:started--;return err
        case <-time.After(30*time.Second):return fmt.Errorf("Consumer %s startup timed out",w.Consumer.Route.ID)
        case ok:=<-ready:
            if !ok{return fmt.Errorf("Consumer %s failed before socket readiness",w.Consumer.Route.ID)}
        }
        fmt.Fprintf(os.Stderr,"Consumer %s ready\n",w.Consumer.Route.ID)
    }
    server:=make(chan error,1)
    go func(){server<-p.Serve(handler)}()
    fmt.Fprintf(os.Stderr,"Starting Router on %s with %d Consumer(s)\n",p.Listen,started)
    select{
    case <-ctx.Done():return nil
    case err=<-exits:started--;if ctx.Err()!=nil{return nil};return err
    case err=<-server:return err
    }
}

// The private pipe carries a single configuration and stays open as a
// lifetime signal. Credentials never enter argv, the environment or a copy
// of the configuration on disk.
func startPoolMember(ctx context.Context,self string,w poolMember,exits chan<- error)(<-chan bool,error){
    cmd:=exec.CommandContext(ctx,self,"consumer","pool-worker")
    cmd.Stderr=os.Stderr
    in,err:=cmd.StdinPipe();if err!=nil{return nil,err}
    out,err:=cmd.StdoutPipe();if err!=nil{in.Close();return nil,err}
    if err=cmd.Start();err!=nil{return nil,err}
    ready:=make(chan bool,1)
    go func(){
        var ack [1]byte
        err:=json.NewEncoder(in).Encode(w)
        if err==nil{_,err=io.ReadFull(out,ack[:])}
        ready<-err==nil&&ack[0]==1
        if err!=nil{in.Close()}
        err=cmd.Wait()
        exits<-fmt.Errorf("Consumer %s exited (%v)",w.Consumer.Route.ID,err)
    }()
    return ready,nil
}

func consumerPoolWorker()error{
    st,err:=os.Stdin.Stat()
    if err!=nil||st.Mode()&os.ModeNamedPipe==0{return core.ErrConfig}
    var w poolMember
    if json.NewDecoder(io.LimitReader(os.Stdin,2<<20)).Decode(&w)!=nil||w.Consumer.Route==nil||w.InstanceID==""{return core.ErrConfig}
    go func(){io.Copy(io.Discard,os.Stdin);os.Exit(0)}()
    return runConsumer(w.Consumer.config(),w.InstanceID,func()error{
        _,err:=os.Stdout.Write([]byte{1})
        return err
    })
}
