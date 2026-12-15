package main

import (
    security "agenux-cli/consumersecurity"
    "os"
    "path/filepath"
    "testing"
)

func TestConsumerConfigurationCompatibility(t *testing.T){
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
        "Runtime":{"Agent":"pi","Model":"demo","Bundle":"/opt/bundle"},
        "MaxConcurrent":3,"Limits":{"Owner":{"DailyTurns":10}}
    }`)
    if err!=nil||cfg.Origin!="https://resource.test"||cfg.Audience!="resource"||cfg.Issuer!="https://issuer.test"||
        cfg.Applications["app"].Tenant!="tenant"||cfg.Runtime.Bundle!="/opt/bundle"||cfg.Runtime.ManagedRoot!=""||
        cfg.StateDir!="/var/lib/example"||cfg.MaxConcurrent!=3||cfg.Limits.Owner.DailyTurns!=10{t.Fatal("legacy layout",err)}
    named,err:=read(`{"Runtime":{"Instance":"codex-main","CodexAuthFile":"/service/auth.json"}}`)
    if err!=nil||named.Runtime.Instance!="codex-main"||named.Runtime.Agent!=""||named.Runtime.Bundle!=""||
        named.Runtime.CodexAuthFile!="/service/auth.json"{t.Fatal("named runtime",err)}
    for _,data:=range []string{
        `{"Runtime":{"UnknownAgentOption":true}}`,
        `{"Runtime":{"Instance":"pi-main","Endpoint":"https://example.invalid"}}`,
        `{"Runtime":{"Instance":"pi-main","APIKey":"unused"}}`,
    }{
        if _,err=read(data);err==nil{t.Fatal("unknown or removed runtime setting accepted")}
    }
}
