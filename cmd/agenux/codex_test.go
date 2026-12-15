package main

import (
    "agenux-cli/internal/core"
    "agenux-cli/internal/deployment"
    "agenux-cli/internal/identity"
    "encoding/json"
    "os"
    "os/user"
    "path/filepath"
    "testing"
)

func TestSystemCodexDiscovery(t *testing.T){
    base,units:=discoveryFixture(t,"codex-main",discoveryConfig{})
    config:=candidateDeployment{Version:2,Scope:"production",Core:core.Config{InstanceName:"codex-main",AgentType:"codex",InstanceID:"10000000-0000-4000-8000-000000000001"},Allowed:[]deployment.Account{{Name:"alice",Identity:"fixture"}},Principals:[]identity.Principal{{Username:"alice"}},Pins:map[string]string{"/opt/codex":"fixture"}}
    query:=func(account,id string)(discoveryResult,error){
        data,_:=json.Marshal(config)
        if err:=os.WriteFile(filepath.Join(base,"instances","codex-main","config.json"),data,0600);err!=nil{t.Fatal(err)}
        return discoverRows(base,units,true,uint32(os.Getuid()),&user.User{Username:account},id,func(name string)bool{return name=="codex-main"})
    }
    rows,err:=query("alice","fixture")
    if err!=nil||len(rows.Instances)!=1||rows.Instances[0].Name!="codex-main"||rows.Instances[0].Type!="codex"||rows.Instances[0].Status!="running"{t.Fatal(rows,err)}
    for _,pair:=range [][2]string{{"bob","fixture"},{"alice","recreated"}}{
        rows,err=query(pair[0],pair[1]);if err!=nil||len(rows.Instances)!=0{t.Fatal("unauthorized discovery")}
    }
    reader:=managementReader{base:base,units:units,linux:true,owner:uint32(os.Getuid())}
    if err=checkInstallTarget(reader,"codex-main","pi");err==nil{t.Fatal("implicit Pi install")}
    if err=checkInstallTarget(reader,"codex-main","codex");err!=nil{t.Fatal(err)}
    if _,err=managementContext(reader,"missing");err==nil{t.Fatal("unregistered instance fallback")}
    config.Core.InstanceName="other"
    if _,err=query("alice","fixture");err==nil{t.Fatal("instance name mismatch")}
    config.Core.InstanceName="codex-main";config.Core.AgentType="unknown"
    if _,err=query("alice","fixture");err==nil{t.Fatal("unknown adapter")}
}
