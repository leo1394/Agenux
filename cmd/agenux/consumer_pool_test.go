package main

import (
    "agenux-cli/internal/core"
    agentruntime "agenux-cli/internal/runtime"
    "os"
    "path/filepath"
    "testing"
)

func TestConsumerPoolInit(t *testing.T){
    path:=filepath.Join(t.TempDir(),"cfg","resource.json")
    args:=[]string{"--config",path}
    if err:=initConsumerPool(args);err!=nil{t.Fatal(err)}
    info,err:=os.Stat(path)
    if err!=nil||info.Mode().Perm()!=0600{t.Fatal("insecure resource template",err)}
    info,err=os.Stat(gatewayPath(path))
    if err!=nil||info.Mode().Perm()!=0600{t.Fatal("insecure gateway template",err)}
    p,err:=readPool(path)
    if err!=nil||p.Secret!=""||p.Replicas!=1||p.Runtime.Instance!="codex-main"||p.Tags!="coding,tools"||p.Applications!=nil{t.Fatal("invalid template",err)}
    second:=filepath.Join(filepath.Dir(path),"second.json")
    if !os.IsExist(initConsumerPool([]string{"--config",second})){t.Fatal("overwrote gateway")}
    if _,e:=os.Stat(second);!os.IsNotExist(e){t.Fatal("partial service configuration")}
    if err=os.WriteFile(path,[]byte("existing"),0600);err!=nil{t.Fatal(err)}
    if !os.IsExist(initConsumerPool(args)){t.Fatal("expected exclusive create")}
    if raw,e:=os.ReadFile(path);e!=nil||string(raw)!="existing"{t.Fatal("existing config changed")}
}

func TestConsumerPoolDefaults(t *testing.T){
    dir:=t.TempDir()
    path:=filepath.Join(dir,"resource.json")
    read:=func(data string)(poolConfig,error){
        t.Helper()
        if err:=os.WriteFile(path,[]byte(data),0600);err!=nil{t.Fatal(err)}
        return readPool(path)
    }
    const base=`"Runtime":{"Instance":"codex-main"},"Tags":"coding,tools"`
    platform:=func(settings string){
        t.Helper()
        if err:=os.WriteFile(gatewayPath(path),[]byte(`{"Origin":"https://ai.example.org"`+settings+"}"),0600);err!=nil{t.Fatal(err)}
    }
    platform("")
    b:=agentruntime.RuntimeBinding{Name:"codex-main",Agent:"codex",ID:"fixed"}
    p,err:=read("{"+base+"}");if err!=nil{t.Fatal(err)}
    r,workers:=p.plan(b)
    if p.Replicas!=1||p.MaxConcurrent!=2||p.Listen!="127.0.0.1:19462"||p.Issuer!=p.Origin||p.Audience!="agenux"||
        p.IntrospectionSocket!=filepath.Join(dir,"introspect.sock")||p.StateDir!=filepath.Join(dir,"consumer-state")||
        p.Limits.HTTPSSlotMode!=core.SlotMultiplexed||p.Limits.Scheduler==nil||!p.Limits.Scheduler.SuspendOnToolWait||
        r.Default!=b.Name||len(r.Services)!=1||r.Config.Route!=nil||len(workers)!=1{t.Fatal("single-service defaults")}
    platform(`,"Secret":"test-private","Issuer":"https://issuer.example.org","IntrospectionURL":"https://internal.example.org/oauth/introspect","CertFile":"cert","KeyFile":"key","StrictPQ":true`)
    p,err=read("{"+base+`,"Replicas":2,"MaxConcurrent":1,"Limits":{"HTTPSSlotMode":"exclusive"}}`)
    if err!=nil{t.Fatal(err)}
    pair,workers:=p.plan(b)
    if len(workers)!=2||pair.Services[0]!=r.Services[0]||pair.Directory!=r.Directory||pair.Services[1].ID!="codex-main-2"||
        pair.Services[1].StateDir==pair.Services[0].StateDir||pair.Issuer==p.Origin||pair.IntrospectionSocket!=""{t.Fatal("unstable pool")}
    for i,w:=range workers{
        c:=w.Consumer.config()
        if c.Listen!=""||c.CertFile!=""||c.KeyFile!=""||c.StrictPQ||c.Origin!=""||!c.Config.WorkerOnly()||w.InstanceID!=b.ID||
            c.Route.ID!=pair.Services[i].ID||c.Route.Directory!=pair.Directory||c.StateDir!=pair.Services[i].StateDir||
            c.Route.Tags!="coding,tools"||pair.Services[i].Tags!=c.Route.Tags||
            c.Limits.HTTPSSlotMode!=core.SlotExclusive||c.Limits.Scheduler==nil||c.MaxConcurrent!=1{t.Fatal("worker boundary")}
    }
    for _,field:=range []string{`"Audience":"guard"`,`"Secret":""`,`"Origin":""`,`"Issuer":""`,`"Applications":{}`,`"Replicas":0`,`"Replicas":65`,`"MaxConcurrent":0`,`"StateDir":"relative"`,`"RouterEnabled":false`,`"Route":{}`,`"Unknown":1`}{
        if _,err=read("{"+base+","+field+"}");err==nil{t.Fatal("accepted",field)}
    }
    if _,err=read("{}");err==nil{t.Fatal("no runtime")}
    if err=os.Chmod(path,0644);err!=nil{t.Fatal(err)}
    if _,err=readPool(path);err==nil{t.Fatal("public configuration")}
}

func TestConsumerPoolDoesNotMigrateDirectState(t *testing.T){
    root,err:=filepath.EvalSymlinks(t.TempDir());if err!=nil{t.Fatal(err)}
    if err=checkPoolState(root);err!=nil{t.Fatal(err)}
    if err=os.WriteFile(filepath.Join(root,"consumer.sqlite"),[]byte("legacy"),0600);err!=nil{t.Fatal(err)}
    if checkPoolState(root)==nil{t.Fatal("standalone state accepted")}
    if _,err=os.Stat(filepath.Join(root,"consumer-route.json"));!os.IsNotExist(err){t.Fatal("unexpected route binding")}
}
