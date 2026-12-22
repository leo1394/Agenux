package main

import (
    security "agenux-cli/consumersecurity"
    consumerhttp "agenux-cli/internal/transport/https"
    "crypto/rand"
    "encoding/base64"
    "errors"
    "fmt"
    "os"
    "os/signal"
    "syscall"
    "time"
)

var errRemovalUnknown=errors.New("cannot confirm old credentials still work, kept the verified change. Check the old node in Console")

func(api nodeAPI)retire(c consumerhttp.Config)error{
    _,err:=api.call(c,"unbind","")
    if err!=nil&&!errors.Is(err,consumerhttp.ErrNodeUnauthorized){
        if _,check:=api.call(c,"status","");check!=nil{return errRemovalUnknown}
    }
    return err
}

func(api nodeAPI)commit(c consumerhttp.Config)(bool,error){
    _,err:=api.call(c,"commit","")
    if err==nil{return true,nil}
    // A timeout may have happened after the server invalidated the old key.
    state,check:=api.call(c,"status","")
    if check==nil&&!state.Pending{return true,nil}
    if check!=nil&&!errors.Is(check,consumerhttp.ErrNodeUnauthorized){
        return true,errors.New("commit outcome unknown, retained candidate and backup. Check consumer status before recovery")
    }
    return false,err
}

func(api nodeAPI)verifyNode(c consumerhttp.Config,after int64,replicas int,pending bool)error{
    deadline:=time.Now().Add(32*time.Second)
    for{
        state,err:=api.call(c,"status","")
        if err==nil&&state.Pending==pending&&(replicas==0||state.Online&&state.Seen>after&&state.Ready>=replicas&&state.Slots>0){return nil}
        if errors.Is(err,consumerhttp.ErrNodeUnauthorized)||replicas==0||time.Now().After(deadline){
            if err!=nil{return err}
            return errors.New("Console did not confirm fresh ready replicas with the expected credential")
        }
        time.Sleep(time.Second)
    }
}

func withProfile(c consumerhttp.Config,s consumerhttp.NodeState)consumerhttp.Config{
    c.Issuer,c.Audience,c.ConsoleTenants=s.Issuer,s.Audience,s.ConsoleTenants
    c.AuthorizationEvents=true
    return c
}

func runLifecycle(opt lifecycleOptions,u poolUnit,in,out *os.File,api nodeAPI)(result error){
    action:=opt.action
    bind:=action=="bind"||action=="rebind"
    dst,err:=lockGateway(opt.path,action!="bind"||opt.replace,action=="bind")
    if err!=nil{return err}
    defer dst.lock.Close()
    old:=dst.g.Config
    if !bind&&action!="migrate"&&action!="restart"&&old.NodeID==""{return errors.New("no Console binding")}
    if action=="rebind"&&old.NodeID==""{return errors.New("use bind to set up a new Consumer")}
    if action=="restart"&&u.unit==""&&u.pid==""{return errors.New("no systemd service, use consumer start --config FILE")}
    if action=="migrate"&&gatewayPath(opt.from)==dst.path{return errors.New("source and target must use separate gateways")}
    var settings poolSettings
    settings.Replicas=1
    settings.MaxConcurrent=2
    _,err=os.Lstat(opt.path)
    fresh:=os.IsNotExist(err)
    if fresh&&action!="bind"||!fresh&&security.ReadConfig(opt.path,&settings)!=nil{return errors.New("expected a private service configuration")}
    pool,err:=validatePoolSettings(opt.path,poolConfig{poolSettings:settings})
    if !fresh&&err!=nil{return err}
    fingerprint,err:=u.probe(true);if err!=nil{return err}
    var src *gatewayFile
    if action=="migrate"{
        src,err=lockGateway(opt.from,true,false);if err!=nil{return err}
        defer src.lock.Close()
        if src.g.NodeID==""||src.g.NodeID==old.NodeID{return errors.New("expected a different bound source gateway")}
    }
    var prior consumerhttp.NodeState
    revoked:=false
    if old.NodeID!=""{
        prior,err=api.call(old,"status","")
        if err!=nil{
            if action!="unbind"||!errors.Is(err,consumerhttp.ErrNodeUnauthorized){return err}
            revoked=true
        }
        if prior.Pending{return errors.New("pending credentials require recovery before changing the binding")}
    }
    if opt.console==""{opt.console=consumerhttp.NodeOrigin(old)}
    if err=dst.check();err!=nil{return err}
    if dst.before!=nil&&(dst.g.Secret!=""||u.pid!=""){
        if err=dst.backup(out);err!=nil{return err}
    }
    var next=old
    origin:=dst.g.Origin
    var candidate string
    var created,stopped,started,final bool
    // Once the service is stopped, finish the switch or rollback even if
    // the invoking terminal disconnects.
    signals:=make(chan os.Signal,1)
    signal.Notify(signals,os.Interrupt,syscall.SIGTERM,syscall.SIGHUP)
    defer signal.Stop(signals)
    defer func(){
        if result==nil||final{return}
        // Never let the source and destination run under one node identity.
        if started{
            if _,e:=u.ctl("stop");e!=nil{result=errors.Join(result,errors.New("cannot stop new Consumer, check backup before recovery"));return}
        }
        if dst.changed{
            if e:=dst.restore();e!=nil{result=errors.Join(result,e);return}
        }
        if src!=nil&&src.changed{
            if e:=src.restore();e!=nil{result=errors.Join(result,e);return}
        }
        if stopped{
            if e:=u.start(fingerprint);e!=nil{result=errors.Join(result,fmt.Errorf("service recovery failed: %w",e))}
        }
        if candidate!=""{
            if _,e:=api.call(old,"cancel",candidate);e!=nil{result=errors.Join(result,fmt.Errorf("candidate cancellation failed: %w",e))}
        }
        if created{
            if e:=api.retire(next);e!=nil{result=errors.Join(result,fmt.Errorf("remove unused node in Console: %w",e))}
        }
    }()
    switch action{
    case "bind","rebind":
        code,e:=bindingCode(in,out,opt.stdin);if e!=nil{return e}
        origin,next,err=api.bind(opt.console,code);if err!=nil{return err}
        if next.NodeID==old.NodeID{return errors.New("Console returned the previous node")}
        created=true
    case "refresh":
        var raw [32]byte
        if _,err=rand.Read(raw[:]);err!=nil{return err}
        secret:=base64.RawURLEncoding.EncodeToString(raw[:])
        state,e:=api.call(old,"refresh",secret)
        if errors.Is(e,consumerhttp.ErrNodeUncertain){state,e=api.call(old,"refresh",secret)}
        if e!=nil{
            if !errors.Is(e,consumerhttp.ErrNodeConflict)&&!errors.Is(e,consumerhttp.ErrNodeUnauthorized){candidate=secret}
            return e
        }
        candidate=secret
        next=withProfile(old,state);next.Secret=candidate
        origin=state.Origin
    case "migrate":
        state,e:=api.call(src.g.Config,"status","");if e!=nil{return e}
        if state.Pending||state.Online||state.Tasks!=0{return errors.New("source must be offline without pending tasks or credentials")}
        if err=src.backup(out);err!=nil{return err}
        origin,next=state.Origin,withProfile(src.g.Config,state)
    case "unbind","restart":
    default:return errors.New("unknown Consumer action")
    }
    select{case <-signals:return errors.New("Consumer operation interrupted");default:}
    if !fresh&&action!="unbind"&&next.NodeID!=""{
        if e:=consumerhttp.CheckRouterTrust(pool.StateDir+"-routes",next);e!=nil{
            return errors.New("cannot reuse existing Router state under another issuer or audience")
        }
    }
    if err=dst.check();err!=nil{return err}
    if u.pid!=""{
        current,e:=u.probe(true);if e!=nil{return e}
        if current!=fingerprint{return errors.New("Consumer configuration or database changed")}
        stopped=true
        if err=u.stop();err!=nil{return err}
    }
    if action=="unbind"{
        if err=dst.install("",consumerhttp.Config{});err!=nil{return err}
        if !revoked{
            if err=api.retire(old);err!=nil{
                if errors.Is(err,errRemovalUnknown){final=true;return err}
                if !errors.Is(err,consumerhttp.ErrNodeUnauthorized){return err}
                revoked=true
            }
        }
        if revoked{fmt.Fprintln(out,"Local binding removed. Credentials were rejected (401), remote deletion is unconfirmed.")}else{fmt.Fprintln(out,"Node unbound.")}
        return nil
    }
    if src!=nil{
        if err=src.install("",consumerhttp.Config{});err!=nil{return err}
    }
    if action!="restart"{
        if fresh{
            if err=writeTemplate(opt.path,poolExample);err!=nil{return err}
        }
        if err=dst.install(origin,next);err!=nil{return err}
    }
    if _,err=readPool(opt.path);err!=nil{return err}
    run:=stopped||u.unit!=""&&(action=="restart"||action=="bind"||action=="rebind"||action=="migrate")
    var baseline int64
    if next.NodeID!=""&&run{
        state,e:=api.call(next,"status","");if e!=nil{return e}
        baseline=state.Server
    }
    replicas:=0
    if run{
        started=true
        if err=u.start(fingerprint);err!=nil{return err}
        replicas=settings.Replicas
    }
    if next.NodeID!=""{
        if err=api.verifyNode(next,baseline,replicas,candidate!="");err!=nil{return err}
    }
    if err=dst.check();err!=nil{return err}
    if src!=nil{if err=src.check();err!=nil{return err}}
    if candidate!=""{
        final,err=api.commit(next)
        if err!=nil{return err}
    }else if old.NodeID!=""&&old.NodeID!=next.NodeID{
        if err=api.retire(old);err!=nil{
            if errors.Is(err,errRemovalUnknown)||errors.Is(err,consumerhttp.ErrNodeUnauthorized){final=true;return errRemovalUnknown}
            return fmt.Errorf("could not retire previous node: %w",err)
        }
    }
    final=true
    fmt.Fprintf(out,"Consumer %s verified: %s\n",action,opt.path)
    if fresh{fmt.Fprintln(out,"Set Runtime and Tags in",opt.path)}
    if !run{fmt.Fprintln(out,"No running pool. Verified configuration and Console credentials only.")}
    return nil
}
