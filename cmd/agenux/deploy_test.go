package main

import (
    "agenux-cli/internal/core"
    "agenux-cli/internal/deployment"
    "agenux-cli/internal/identity"
    "bytes"
    "encoding/json"
    "os"
    "os/exec"
    "path/filepath"
    "strings"
    "testing"
)

func TestRuntimeOnlyIsNeverAnSSHDeployment(t *testing.T){
    c:=candidateDeployment{Version:2,Scope:"production",RuntimeOnly:true,Core:core.Config{InstanceName:"pool",AgentType:"codex"},Principals:[]identity.Principal{{ID:deploymentTestPrincipal,UID:501,Username:"fixture"}},Pins:map[string]string{"/fixed":"hash"}}
    if !validDeploymentScope(c){t.Fatal("runtime-only production rejected")}
    base,units:=discoveryFixture(t,"pool",discoveryConfig{Agent:"codex"})
    data,err:=json.Marshal(c);if err!=nil{t.Fatal(err)}
    if err=os.WriteFile(filepath.Join(base,"instances","pool","config.json"),data,0600);err!=nil{t.Fatal(err)}
    m:=managementReader{base:base,units:units,linux:true,owner:uint32(os.Getuid()),query:func(string,...string)([]byte,error){return nil,nil}}
    var out bytes.Buffer
    if err=m.status("pool",&out);err!=nil||!strings.Contains(out.String(),"Transport: https")||!strings.Contains(out.String(),"MFA: disabled"){t.Fatal(out.String(),err)}
    c.Allowed=[]deployment.Account{{Name:"login",UID:502}}
    if validDeploymentScope(c){t.Fatal("runtime-only deployment admitted SSH login")}
    c.Allowed=nil;c.Scope=""
    if validDeploymentScope(c){t.Fatal("runtime publication outside production")}
}

func TestDeploymentHelpAndDispatch(t *testing.T){
    for _,path:=range []string{"init","instance create","https enable","service start","doctor"}{
        help,err:=renderHelp(strings.Fields(path),false)
        if err!=nil||!strings.Contains(help,"agenux "+path){t.Fatal(path,help,err)}
    }
    if _,err:=commandArgs([]string{"service","start","--all"});err!=nil{t.Fatal(err)}
    if _,err:=commandArgs([]string{"--instance","a","service","start","--all"});err==nil{t.Fatal("ambiguous target")}
    if _,err:=commandArgs([]string{"service","start","--anything"});err==nil{t.Fatal("unexpected start argument")}
}

func TestFreshDeployment(t *testing.T){
    if _,err:=exec.LookPath("python3");err!=nil{t.Skip("requires Python 3")}
    cmd:=exec.Command("python3","-I","-S","testdata/deploy_test.py")
    cmd.Stdin=strings.NewReader(managedUpgrade+"\n"+hostDeployment)
    if out,err:=cmd.CombinedOutput();err!=nil{t.Fatalf("%v: %s",err,out)}
}
