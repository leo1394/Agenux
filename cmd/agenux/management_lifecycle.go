package main

import (
    "context"
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "path/filepath"
    "time"
)

// Changes target only the selected registered unit; installation and state are untouched.
type serviceLifecycle struct {
    reader managementReader
    change func(string,...string)error
    wait func(func()(bool,error))error
}
func managementChange(command string,args ...string)error{
    ctx,cancel:=context.WithTimeout(context.Background(),35*time.Second);defer cancel()
    child:=exec.CommandContext(ctx,command,args...);child.WaitDelay=time.Second
    if err:=child.Run();err!=nil{if ctx.Err()!=nil{return ctx.Err()};return errors.New("service manager operation failed")};return nil
}
func waitServiceState(check func()(bool,error))error{
    deadline:=time.Now().Add(30*time.Second)
    for{done,err:=check();if err!=nil{return err};if done{return nil};if !time.Now().Before(deadline){return errors.New("service transition timed out")};time.Sleep(100*time.Millisecond)}
}
func(s serviceLifecycle)boot(label string,enabled bool)error{
    action:="disable";if enabled{action="enable"}
    if s.reader.linux{return s.change("/usr/bin/systemctl",action,label)}
    return s.change("/bin/launchctl",action,"system/"+label)
}
func(s serviceLifecycle)stop(label string)error{
    active,err:=s.reader.running(label);if err!=nil||!active{return err}
    if s.reader.linux{err=s.change("/usr/bin/systemctl","stop",label)}else{err=s.change("/bin/launchctl","bootout","system/"+label)}
    if err!=nil{return err}
    return s.wait(func()(bool,error){active,e:=s.reader.running(label);return !active,e})
}
func(s serviceLifecycle)apply(name,action string,forever bool,out io.Writer)error{
    if (action!="stop"&&action!="restart"&&action!="start")||(forever&&action!="stop"){return errors.New("invalid lifecycle operation")}
    base,unit,label,err:=s.reader.paths(name);if err!=nil{return err}
    if err=trustedServiceFile(unit,s.reader.owner);err!=nil{return err}
    if _,err=readDiscoveryConfig(filepath.Join(base,"config.json"),s.reader.owner);err!=nil{return err}
    if action=="start"{if err=s.boot(label,true);err!=nil{return err};active,e:=s.reader.running(label);if e!=nil{return e};if !active{if err=s.startRegistered(base,unit,label);err!=nil{return err}}else if err=trustedServiceFile(filepath.Join(base,"ready"),s.reader.owner);err!=nil{return err};_,err=fmt.Fprintln(out,"Service ready");return err}
    if action=="restart"{if err=s.boot(label,true);err!=nil{return err}}
    if err=s.stop(label);err!=nil{return err}
    if action=="stop"{
        if forever{if err=s.boot(label,false);err!=nil{return err}}
        _,err=fmt.Fprintln(out,"Service stopped");return err
    }
    if err=s.startRegistered(base,unit,label);err!=nil{return err}
    _,err=fmt.Fprintln(out,"Service ready");return err
}
func(s serviceLifecycle)startRegistered(base,unit,label string)error{
    var err error
    if err=os.Remove(filepath.Join(base,"ready"));err!=nil&&!os.IsNotExist(err){return err}
    if s.reader.linux{
        if err=s.change("/usr/bin/systemctl","daemon-reload");err!=nil{return err}
        err=s.change("/usr/bin/systemctl","start",label)
    }else{err=s.change("/bin/launchctl","bootstrap","system",unit)}
    if err!=nil{return err}
    if err=s.wait(func()(bool,error){
        err:=trustedServiceFile(filepath.Join(base,"ready"),s.reader.owner)
        if os.IsNotExist(err){return false,nil};if err!=nil{return false,err}
        return s.reader.running(label)
    });err!=nil{return err}
    return nil
}
func lifecycleCommand(args []string,out io.Writer)error{
    if len(args)==0{return errors.New("expected service operation")}
    forever:=len(args)==2&&args[1]=="--forever"
    if len(args)!=1&&!forever{return errors.New("usage: agenux service stop [--forever] | restart")}
    if os.Geteuid()!=0{return errors.New("This operation requires sudo")}
    name:=os.Getenv("AGENUX_INSTANCE");if name==""{name="default"}
    return (serviceLifecycle{reader:hostManagementReader(),change:managementChange,wait:waitServiceState}).apply(name,args[0],forever,out)
}

func serviceLogs(args []string)error{
    follow:=len(args)==1&&args[0]=="--follow"
    if len(args)!=0&&!follow{return errors.New("usage: agenux service logs [--follow]")}
    name:=os.Getenv("AGENUX_INSTANCE");if name==""{name="default"}
    reader:=hostManagementReader();base,_,label,err:=reader.paths(name);if err!=nil{return err}
    command:="/usr/bin/tail";argv:=[]string{"-n","100"}
    if reader.linux{command="/usr/bin/journalctl";argv=[]string{"-u",label,"-n","100"}}
    if follow{argv=append(argv,"-f")}
    if !reader.linux{var schema struct{Version int;Scope string};if err=readTrustedManagementConfig(filepath.Join(base,"config.json"),reader.owner,&schema);err!=nil{return err};log:="service.log";if schema.Scope=="production"&&schema.Version==2{log="supervisor.log"};argv=append(argv,filepath.Join(base,log))}
    child:=exec.Command(command,argv...);child.Stdin=os.Stdin;child.Stdout=os.Stdout;child.Stderr=os.Stderr
    return child.Run()
}

// Legacy installation flags are supported only for legacy instances. A
// production instance must use the hash-pinned, journaled installation plan.
func refuseProductionLegacyManagement(reader managementReader)error{
    name:=os.Getenv("AGENUX_INSTANCE");if name==""{name="default"}
    base,_,_,err:=reader.paths(name);if err!=nil{return err}
    var schema struct{Version int;Scope string}
    if err=readTrustedManagementConfig(filepath.Join(base,"config.json"),reader.owner,&schema);err!=nil{if os.IsNotExist(err){return nil};return err}
    if schema.Scope=="production"||schema.Version==2{return errors.New("production service changes require agenux installation preflight|apply|recover|rollback --plan; legacy installation flags and uninstall are refused")}
    return nil
}
