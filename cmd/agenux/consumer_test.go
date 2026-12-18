package main

import (
    security "agenux-cli/consumersecurity"
    "os"
    "path/filepath"
    "testing"
)

func TestConsumerRouterSwitch(t *testing.T){
    path:=filepath.Join(t.TempDir(),"service.json")
    for _,tc:=range []struct{data string;ok bool}{
        {`{"Route":{"ID":"coding","Tags":"coding","Directory":"/var/lib/agenux/routes"}}`,true},
        {`{"RouterEnabled":true,"Route":{"ID":"coding","Tags":"coding","Directory":"/var/lib/agenux/routes"}}`,true},
        {`{"RouterEnabled":false,"Listen":"127.0.0.1:9081"}`,true},
        {`{"Listen":"127.0.0.1:9081"}`,false},
        {`{"Route":{"ID":"coding"}}`,false},
        {`{"Route":{"ID":"coding","Tags":"coding"},"Applications":{}}`,false},
        {`{"Route":{"ID":"coding","Tags":"coding"},"Secret":"private"}`,false},
        {`{"Route":{"ID":"coding","Tags":"coding"},"Origin":"https://ai.test"}`,false},
        {`{"Route":{"ID":"coding","Tags":"coding"},"Audience":"app"}`,false},
        {`{"RouterEnabled":true}`,false},
        {`{"RouterEnabled":false,"Route":{"ID":"coding","Tags":"coding","Directory":"/var/lib/agenux/routes"}}`,false},
        {`{"RouterEnabled":"false"}`,false},
    }{
        if err:=os.WriteFile(path,[]byte(tc.data),0600);err!=nil{t.Fatal(err)}
        var cfg consumerConfig
        err:=security.ReadConfig(path,&cfg)
        if err==nil{err=cfg.checkRouter()}
        if err==nil&&cfg.Route!=nil&&cfg.Limits.HTTPSSlotMode!="multiplexed"{t.Fatal("routed default")}
        if err==nil&&cfg.Route==nil&&cfg.Limits.HTTPSSlotMode!="exclusive"{t.Fatal("direct default")}
        if (err==nil)!=tc.ok{t.Fatalf("router switch %s: %v",tc.data,err)}
    }
}

func TestConsumerConfiguration(t *testing.T){
    path:=filepath.Join(t.TempDir(),"service.json")
    read:=func(data string)(consumerConfig,error){
        t.Helper()
        if err:=os.WriteFile(path,[]byte(data),0600);err!=nil{t.Fatal(err)}
        var cfg consumerConfig
        err:=security.ReadConfig(path,&cfg)
        return cfg,err
    }
    cfg,err:=read(`{
        "Origin":"https://resource.test","Issuer":"https://issuer.test","Audience":"resource",
        "Applications":{"app":{"Tenant":"tenant","App":"app"}},"StateDir":"/var/lib/example",
        "Runtime":{"Instance":"pi-main","Model":"demo"},
        "MaxConcurrent":3,"Limits":{"Owner":{"DailyTurns":10}}
    }`)
    if err!=nil||cfg.Origin!="https://resource.test"||cfg.Audience!="resource"||cfg.Issuer!="https://issuer.test"||
        cfg.Applications["app"].Tenant!="tenant"||cfg.Runtime.Instance!="pi-main"||
        cfg.StateDir!="/var/lib/example"||cfg.MaxConcurrent!=3||cfg.Limits.Owner.DailyTurns!=10{t.Fatal("resource config",err)}
    named,err:=read(`{"Runtime":{"Instance":"codex-main","CodexAuthFile":"/service/auth.json"}}`)
    if err!=nil||named.Runtime.Instance!="codex-main"||named.Runtime.Agent!=""||
        named.Runtime.CodexAuthFile!="/service/auth.json"{t.Fatal("named runtime",err)}
    for _,data:=range []string{
        `{"Runtime":{"UnknownAgentOption":true}}`,
        `{"Runtime":{"Bundle":"old"}}`,
        `{"Runtime":{"ManagedRoot":"old"}}`,
        `{"Runtime":{"BunExecutable":"old"}}`,
        `{"Limits":{"Scheduler":{"SuspendCodex":true}}}`,
        `{"Runtime":{"Instance":"pi-main","Endpoint":"https://example.invalid"}}`,
        `{"Runtime":{"Instance":"pi-main","APIKey":"unused"}}`,
    }{
        if _,err=read(data);err==nil{t.Fatal("unknown or removed runtime setting accepted")}
    }
}
