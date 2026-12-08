package main

import (
    "bytes"
    "errors"
    "os"
    "os/user"
    "os/signal"
    "syscall"
    "time"
    "io"
    "path/filepath"
    "strconv"
    "strings"
    "testing"
)
func syntheticNativeContext(t *testing.T,kind string)nativeAgentContext{
    t.Helper();account,err:=user.Current();if err!=nil{t.Fatal(err)}
    return nativeAgentContext{account:account,home:filepath.Join(t.TempDir(),"state"),config:&nativeManagementConfig{discoveryConfig:discoveryConfig{Agent:kind}}}
}
func TestNativeAgentUsesPinnedProgramsAndContext(t *testing.T){
    c:=syntheticNativeContext(t,"opencode");c.config.AgentExecutable="/pinned/opencode"
    plan,err:=planNativeAgent(c,[]string{"--","--version","a;echo unwanted"},[]string{"HOME=/wrong","USER=wrong","PATH=/wrong","SYNTHETIC=kept"},os.Geteuid(),"")
    if err!=nil{t.Fatal(err)}
    if plan.executable!="/pinned/opencode"||len(plan.args)!=2||plan.args[1]!="a;echo unwanted"||plan.directory!=c.account.HomeDir||plan.credential!=nil{t.Fatal(plan)}
    env:=strings.Join(plan.environment,"\n")
    for _,expected:=range []string{"HOME="+c.account.HomeDir,"USER="+c.account.Username,"AGENUX_HOME="+c.home,"SYNTHETIC=kept"}{if !strings.Contains(env,expected){t.Fatal("missing environment binding",expected)}}
    c.config.Agent="pi";c.config.Bun="/pinned/bun";c.config.Runtime="/managed/runtime";c.config.PiConfigDir="/provider/config"
    plan,err=planNativeAgent(c,nil,nil,os.Geteuid(),"/unused");if err!=nil{t.Fatal(err)}
    if plan.executable!="/pinned/bun"||plan.args[0]!="/managed/runtime/node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js"{t.Fatal(plan)}
    c.config.PiEntry="/external/pi.js";plan,err=planNativeAgent(c,nil,nil,os.Geteuid(),"")
    if err!=nil||plan.args[0]!="/external/pi.js"||!strings.Contains(strings.Join(plan.environment,"\n"),"PI_CODING_AGENT_DIR=/provider/config"){t.Fatal(plan,err)}
}
func TestNativeAgentRejectsOtherAccountAndRelativeProgram(t *testing.T){
    c:=syntheticNativeContext(t,"opencode");c.config.AgentExecutable="./untrusted"
    if _,err:=planNativeAgent(c,nil,nil,os.Geteuid(),"");err==nil{t.Fatal("accepted relative executable")}
    c.config.AgentExecutable="/pinned/opencode";uid,_:=strconv.Atoi(c.account.Uid)
    if _,err:=planNativeAgent(c,nil,nil,uid+1,"");err==nil{t.Fatal("accepted other account")}
    copyAccount:=*c.account;copyAccount.Uid="0";c.account=&copyAccount
    if _,err:=planNativeAgent(c,nil,nil,0,"");err==nil{t.Fatal("accepted root Agent")}
}
func TestNativeAgentPathSearchIgnoresWorkingDirectory(t *testing.T){
    dir:=t.TempDir();program:=filepath.Join(dir,"synthetic");os.WriteFile(program,[]byte("fixture"),0700)
    if _,err:=nativeExecutable("synthetic",".:relative:");err==nil{t.Fatal("searched relative directory")}
    got,err:=nativeExecutable("synthetic",dir);if err!=nil||got!=program{t.Fatal(got,err)}
}
func TestNativeAgentRunsExactArgsAndPreservesExitStatus(t *testing.T){
    var out bytes.Buffer
    plan:=nativeAgentPlan{executable:"/bin/sh",args:[]string{"-c","printf '%s' \"$1\"; exit 37","synthetic","literal;not-a-command"},directory:t.TempDir(),environment:[]string{"PATH=/usr/bin:/bin"}}
    err:=executeNativeAgent(plan,nil,&out,&out);var exit *nativeAgentExit
    if !errors.As(err,&exit)||exit.code!=37||out.String()!="literal;not-a-command"{t.Fatal(err,out.String())}
}
func TestManagementContextNeverFallsBackFromUnsafeConfig(t *testing.T){
    base,units:=discoveryFixture(t,"default",discoveryConfig{ServiceUser:"absent-synthetic-user"})
    reader:=managementReader{base:base,units:units,linux:true,owner:uint32(os.Getuid())}
    if _,err:=managementContext(reader,"default");err==nil{t.Fatal("unknown account accepted")}
    config:=filepath.Join(base,"config.json");os.Chmod(config,0666)
    if _,err:=managementContext(reader,"default");err==nil{t.Fatal("unsafe config fell back")}
}

func TestNativeAgentSignalChild(t *testing.T){
    if os.Getenv("AGENUX_SYNTHETIC_SIGNAL")!="1"{return}
    signals:=make(chan os.Signal,1);signal.Notify(signals,syscall.SIGTERM)
    if err:=os.WriteFile(os.Getenv("AGENUX_SYNTHETIC_READY"),[]byte("ready"),0600);err!=nil{os.Exit(90)}
    <-signals;os.Exit(23)
}
func TestNativeAgentForwardsSignalAndWaits(t *testing.T){
    program,err:=os.Executable();if err!=nil{t.Fatal(err)}
    ready:=filepath.Join(t.TempDir(),"ready")
    plan:=nativeAgentPlan{executable:program,args:[]string{"-test.run=^TestNativeAgentSignalChild$"},directory:t.TempDir(),environment:[]string{"AGENUX_SYNTHETIC_SIGNAL=1","AGENUX_SYNTHETIC_READY="+ready}}
    signals:=make(chan os.Signal,1);done:=make(chan error,1)
    go func(){done<-runNativeAgent(plan,nil,io.Discard,io.Discard,signals)}()
    deadline:=time.Now().Add(5*time.Second)
    for{if _,err=os.Stat(ready);err==nil{break};if time.Now().After(deadline){signals<-syscall.SIGKILL;<-done;t.Fatal("child not ready")};time.Sleep(10*time.Millisecond)}
    signals<-syscall.SIGTERM
    select{case err=<-done:var exit *nativeAgentExit;if !errors.As(err,&exit)||exit.code!=23{t.Fatal(err)}
    case <-time.After(5*time.Second):signals<-syscall.SIGKILL;<-done;t.Fatal("child signal was not forwarded")}
}

func TestNativeAgentAdministrativePlanDropsToSelectedAccount(t *testing.T){
    c:=syntheticNativeContext(t,"opencode");c.config.AgentExecutable="/pinned/opencode"
    plan,err:=planNativeAgent(c,nil,nil,0,"");if err!=nil{t.Fatal(err)}
    uid,_:=strconv.ParseUint(c.account.Uid,10,32);gid,_:=strconv.ParseUint(c.account.Gid,10,32)
    if plan.credential==nil||plan.credential.Uid!=uint32(uid)||plan.credential.Gid!=uint32(gid)||plan.credential.NoSetGroups{t.Fatal("missing explicit credential drop")}
    groups,err:=c.account.GroupIds();if err!=nil{t.Fatal(err)}
    if len(groups)!=len(plan.credential.Groups){t.Fatal("inherited administrator groups")}
    for i,group:=range groups{if strconv.FormatUint(uint64(plan.credential.Groups[i]),10)!=group{t.Fatal("unexpected group")}}
}
func TestNativeAgentStandalonePresets(t *testing.T){
    dir:=t.TempDir()
    for _,name:=range []string{"opencode","codex","claude"}{os.WriteFile(filepath.Join(dir,name),[]byte("synthetic"),0700)}
    for kind,name:=range map[string]string{"opencode":"opencode","codex":"codex","claude-code":"claude"}{
        c:=syntheticNativeContext(t,kind)
        plan,err:=planNativeAgent(c,[]string{"--version"},[]string{"PATH="+dir},os.Geteuid(),"")
        if err!=nil||plan.executable!=filepath.Join(dir,name)||len(plan.args)!=1||plan.args[0]!="--version"{t.Fatal(kind,plan,err)}
    }
}
