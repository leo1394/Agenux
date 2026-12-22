package main

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/core"
    "agenux-cli/internal/deployment"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/runtime"
    "context"
    _ "embed"
    "errors"
    "io"
    "os"
    "os/exec"
    "os/signal"
    "path/filepath"
    "runtime"
    "syscall"
    "time"
)

//go:embed deploy.py
var hostDeployment string

func systemInstall(self string)bool{
    release:=filepath.Dir(filepath.Dir(self))
    return runtime.GOOS=="linux"&&filepath.Dir(release)=="/usr/local/lib/agenux"&&installedRelease.MatchString(filepath.Base(release))&&self==filepath.Join(release,"bin","agenux")
}

func deployHost(self string,args []string)error{
    if !systemInstall(self)||execution.ValidateAdministratorPath(self,false)!=nil{return errors.New("requires the Linux system installation in /usr/local")}
    if os.Geteuid()!=0{
        cmd:=exec.Command("/usr/bin/sudo",append([]string{"--",self},args...)...)
        cmd.Stdin,cmd.Stdout,cmd.Stderr=os.Stdin,os.Stdout,os.Stderr
        return cmd.Run()
    }
    if args[0]=="instance"{
        ssh:=true
        for _,a:=range args{if a=="--https-only"{ssh=false}}
        if ssh{
            lock,err:=deployment.OpenSystemSSH();if err!=nil{return err}
            defer lock.Close()
        }
    }
    script:="__name__='deployment'\n"+managedUpgrade+"\n"+hostDeployment
    cmd:=systemCommand("/usr/bin/python3",append([]string{"-I","-S","-c",script,self,os.Getenv("SUDO_USER")},args...)...)
    if args[0]=="instance"{
        proxy,err:=upgradeProxyEnv(true,"/etc/agenux/upgrade-proxy");if err!=nil{return err}
        cmd.Env=append(cmd.Env,proxy...)
    }
    cmd.Stdin,cmd.Stdout,cmd.Stderr=os.Stdin,os.Stdout,os.Stderr
    return cmd.Run()
}

// These helpers only render an SSH change or inspect the live selector. The
// transaction owns publication, service reloads and rollback under the host lock.
func deploymentHelper(args []string)error{
    if len(args)==3&&args[0]=="binding"{
        b,err:=agentruntime.LookupRuntime(args[1]);if err!=nil{return err}
        if b.ID!=args[2]{return agentruntime.ErrRuntimeInstance}
        return nil
    }
    if len(args)==2&&args[0]=="ssh-config"{
        c,err:=readCandidateDeployment(args[1]);if err!=nil{return err}
        if c.RuntimeOnly||c.Scope!="production"{return errors.New("A2X is not enabled")}
        data,err:=io.ReadAll(io.LimitReader(os.Stdin,1048577));if err!=nil{return err}
        out,err:=deployment.SSHConfig(data,c.Core.InstanceName,c.Binary,c.PublicSocket,true);if err!=nil{return err}
        _,err=os.Stdout.Write(out);return err
    }
    if len(args)==4&&args[0]=="install-pi"{
        ctx,cancel:=context.WithTimeout(context.Background(),10*time.Minute);defer cancel()
        return agentruntime.InstallBridge(ctx,adapter.Profile{Type:"pi",Executable:args[1],Bridge:args[2]},args[3])
    }
    return errors.New("invalid deployment helper")
}

// HTTPS-only instances own a live runtime selector, never a public socket,
// execution broker, SSH identity or MFA enrollment.
func superviseRuntime(path string,c candidateDeployment,r core.Runtime,uid uint32)error{
    ctx,cancel:=signal.NotifyContext(context.Background(),syscall.SIGTERM,syscall.SIGINT);defer cancel()
    marker:=filepath.Join(filepath.Dir(path),"ready")
    if err:=candidateReadyFile(marker,false);err!=nil{return err}
    admission:=filepath.Join(filepath.Dir(path),"admission.json")
    original,err:=os.Lstat(admission);if err!=nil{return err}
    ok,err:=deployment.AdmissionReady(path,c.Binary,c.Core.InstanceName);if err!=nil{return err}
    if !ok{return errors.New("runtime admission required")}
    profile:=r.Profiles[c.Principals[0].ID]
    withdraw,err:=agentruntime.PublishRuntime(c.Core.InstanceName,c.Core.InstanceID,uid,[]adapter.Profile{profile.Native});if err!=nil{return err}
    defer withdraw()
    if err=candidateReadyFile(marker,true);err!=nil{return err}
    defer candidateReadyFile(marker,false)
    var schedule runtimeSchedule
    defer schedule.stop()
    timer:=time.NewTicker(time.Second);defer timer.Stop()
    for{
        select{
        case <-ctx.Done():return nil
        case now:=<-timer.C:
            current,e:=os.Lstat(admission)
            if e!=nil||!os.SameFile(original,current)||current.ModTime()!=original.ModTime(){return errors.New("runtime admission changed")}
            schedule.tick(ctx,now,path,c)
        }
    }
}
