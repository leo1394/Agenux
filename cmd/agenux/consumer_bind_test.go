package main

import (
    agentruntime "agenux-cli/internal/runtime"
    consumerhttp "agenux-cli/internal/transport/https"
    "encoding/json"
    "errors"
    "os"
    "path/filepath"
    "reflect"
    "strings"
    "testing"
)

func fixtureNodeAction(c consumerhttp.Config,action,secret string)(consumerhttp.NodeState,error){
    return consumerhttp.NodeState{NodeID:c.NodeID,Origin:"https://gateway",Audience:c.Audience,Issuer:c.Issuer,ConsoleTenants:c.ConsoleTenants},nil
}

func TestBindConsumerConfig(t *testing.T){
    dir:=t.TempDir()
    path:=filepath.Join(dir,"resource.json")
    gateway:=gatewayPath(path)
    opt,err:=parseLifecycle("bind",[]string{"--console","https://localhost:9443","--code-stdin","--config",path})
    if err!=nil{t.Fatal(err)}
    code,secret:=strings.Repeat("A",43),strings.Repeat("s",43)
    count:=0
    exchange:=func(origin,input string)(string,consumerhttp.Config,error){
        count++
        if origin!=opt.console||input!=code{t.Error("incorrect input")}
        return "https://gateway",consumerhttp.Config{NodeID:strings.Repeat("n",43),Secret:secret,Issuer:"https://issuer",
            Audience:"aud",IntrospectionURL:origin+"/nodes/v1/oauth/introspect",AuthorizationEvents:true,ConsoleTenants:[]string{"tenant"}},nil
    }
    bind:=func(fn nodeExchange)error{
        in,w,_:=os.Pipe();defer in.Close()
        w.WriteString(code+"\r\n");w.Close()
        r,out,_:=os.Pipe();defer r.Close()
        err:=runLifecycle(opt,poolUnit{path:opt.path},in,out,nodeAPI{bind:fn,call:fixtureNodeAction});out.Close()
        buf:=make([]byte,2048);n,_:=r.Read(buf)
        if strings.Contains(string(buf[:n]),secret)||strings.Contains(string(buf[:n]),code){t.Fatal("credential printed")}
        return err
    }
    if err=bind(exchange);err!=nil{t.Fatal(err)}
    if st,e:=os.Stat(gateway);e!=nil||st.Mode().Perm()!=0600{t.Fatal("gateway permissions")}
    if err=bind(exchange);err==nil||count!=1{t.Fatal("unconfirmed replacement consumed a code")}
    p,err:=readPool(path);if err!=nil{t.Fatal(err)}
    if p.Origin!="https://gateway"||p.IntrospectionSocket!=""||p.IntrospectionURL!=opt.console+"/nodes/v1/oauth/introspect"||p.Secret!=secret{t.Fatal("incorrect profile")}
    _,workers:=p.plan(agentruntime.RuntimeBinding{Name:"codex-main"})
    raw,_:=json.Marshal(workers)
    if strings.Contains(string(raw),secret)||strings.Contains(string(raw),opt.console)||!workers[0].Consumer.config().Config.WorkerOnly(){t.Fatal("leaked platform data")}
    service:=`{"Tags":"private","Runtime":{"Instance":"default"},"MaxConcurrent":1}`
    os.WriteFile(path,[]byte(service),0600)
    original:=`{"Origin":"https://old","Listen":"127.0.0.1:29462","IntrospectionSocket":"/old.sock","AgentStatusSocket":"/status.sock","Secret":"old","CertFile":"tls","KeyFile":"key","StrictPQ":true}`
    os.WriteFile(gateway,[]byte(original),0600)
    opt.replace=true
    if bind(func(string,string)(string,consumerhttp.Config,error){return "",consumerhttp.Config{},errors.New("expired")})==nil{t.Fatal("failed bind accepted")}
    if b,_:=os.ReadFile(gateway);string(b)!=original{t.Fatal("modified gateway on failure")}
    if err=bind(exchange);err!=nil{t.Fatal(err)}
    p,err=readPool(path);if err!=nil{t.Fatal(err)}
    if p.Listen!="127.0.0.1:29462"||p.IntrospectionSocket!=""||p.CertFile!="tls"||p.KeyFile!="key"||!p.StrictPQ||p.AgentStatusSocket!="/status.sock"{t.Fatal("local settings changed")}
    if b,_:=os.ReadFile(path);string(b)!=service{t.Fatal("service changed")}
    opt.replace=false
    for _,template:=range []string{gatewayExample,`{"Origin":"https://ai.example.com","Listen":"127.0.0.1:19462","IntrospectionSocket":"/run/agenux-console/introspect.sock","Secret":""}`}{
        os.WriteFile(gateway,[]byte(template),0600)
        if err=bind(exchange);err!=nil{t.Fatal(err)}
    }
    opt.replace=true
    if bind(func(a,b string)(string,consumerhttp.Config,error){
        os.WriteFile(gateway,[]byte(original),0600)
        return exchange(a,b)
    })==nil{t.Fatal("clobbered concurrent edit")}
    if b,_:=os.ReadFile(gateway);string(b)!=original{t.Fatal("lost independent change")}
    os.Remove(gateway)
    if err=os.Symlink(path,gateway);err!=nil{t.Fatal(err)}
    prev:=count
    if bind(exchange)==nil||count!=prev{t.Fatal("followed symlink")}
}

func TestConsoleCommands(t *testing.T){
    t.Setenv("HOME",t.TempDir())
    init:=[]string{"init","--config","/tmp/file","--origin","https://public","--console-url","https://private","--redis-socket","/sock"}
    if got,err:=consoleArgs(init);err!=nil||!reflect.DeepEqual(got,init){t.Fatal(err)}
    if got,err:=consoleArgs([]string{"start"});err!=nil||got[0]!=filepath.Join(os.Getenv("HOME"),".config/agenux-console/issuer.json"){t.Fatal(err)}
    if got,err:=consoleArgs([]string{"start","--config","/tmp/file"});err!=nil||!reflect.DeepEqual(got,[]string{"/tmp/file"}){t.Fatal(err)}
    for _,args:=range [][]string{{"start","--origin","URL"},{"init","--config","x","--config","y"},{"admin-key"}}{
        if _,err:=consoleArgs(args);err==nil{t.Fatal(args)}
    }
    for _,args:=range [][]string{{"--code","value"},{"--config","gateway.json"},{"--console","https://other"},{"--code-stdin","--code-stdin"}}{
        if _,err:=parseLifecycle("bind",append([]string{"--console","https://localhost"},args...));err==nil{t.Fatal(args)}
    }
}
