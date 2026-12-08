package main

import (
    "bytes"
    "errors"
    "os"
    "os/exec"
    "path/filepath"
    "strings"
    "testing"
)

func TestManagementLifecycleOnlyChangesSelectedUnit(t *testing.T){
    for _,action:=range []string{"stop","restart"}{t.Run(action,func(t *testing.T){
        base,units:=discoveryFixture(t,"isolated",discoveryConfig{Agent:"pi",MFA:true})
        dir:=filepath.Join(base,"instances","isolated");ready:=filepath.Join(dir,"ready");os.WriteFile(ready,[]byte("old"),0600)
        config:=filepath.Join(dir,"config.json");before,_:=os.ReadFile(config)
        active:=true;inactive:=exec.Command("/bin/sh","-c","exit 3").Run();var commands []string
        reader:=managementReader{base:base,units:units,linux:true,owner:uint32(os.Getuid()),query:func(string,...string)([]byte,error){if active{return nil,nil};return nil,inactive}}
        flow:=serviceLifecycle{reader:reader,change:func(command string,args ...string)error{
            if command!="/usr/bin/systemctl"{t.Fatal(command)};commands=append(commands,strings.Join(args," "))
            if args[0]=="stop"{active=false};if args[0]=="start"{active=true;return os.WriteFile(ready,[]byte("new"),0600)};return nil
        },wait:func(check func()(bool,error))error{done,err:=check();if err!=nil{return err};if !done{return errors.New("unexpected wait")};return nil}}
        var out bytes.Buffer
        if err:=flow.apply("isolated",action,action=="stop",&out);err!=nil{t.Fatal(err)}
        after,_:=os.ReadFile(config);if !bytes.Equal(before,after){t.Fatal("changed saved configuration")}
        expected:="stop agenux-isolated.service|disable agenux-isolated.service"
        if action=="restart"{expected="enable agenux-isolated.service|stop agenux-isolated.service|daemon-reload|start agenux-isolated.service"}
        if strings.Join(commands,"|")!=expected{t.Fatal(commands)}
    })}
}
func TestManagementLifecycleNeverRestartsRetiringUnit(t *testing.T){
    base,units:=discoveryFixture(t,"default",discoveryConfig{})
    var commands []string
    flow:=serviceLifecycle{reader:managementReader{base:base,units:units,linux:true,owner:uint32(os.Getuid()),query:func(string,...string)([]byte,error){return nil,nil}},change:func(_ string,args ...string)error{commands=append(commands,args[0]);return nil},wait:func(func()(bool,error))error{return errors.New("retiring")}}
    if err:=flow.apply("default","restart",false,&bytes.Buffer{});err==nil{t.Fatal("restarted retiring unit")}
    if strings.Join(commands,",")!="enable,stop"{t.Fatal(commands)}
    if err:=flow.apply("default","restart",true,&bytes.Buffer{});err==nil{t.Fatal("accepted forever restart")}
}

func TestProductionManagementCannotFallBackToLegacyInstaller(t *testing.T){
    t.Setenv("AGENUX_INSTANCE","default")
    base,units:=discoveryFixture(t,"default",discoveryConfig{})
    reader:=managementReader{base:base,units:units,linux:true,owner:uint32(os.Getuid())}
    path:=filepath.Join(base,"config.json")
    for _,raw:=range []string{`{"Version":2,"Scope":"production"}`,`{"Version":2}`,`{"Scope":"production"}`,`{broken`}{
        if err:=os.WriteFile(path,[]byte(raw),0600);err!=nil{t.Fatal(err)}
        if err:=refuseProductionLegacyManagement(reader);err==nil{t.Fatal("production or invalid configuration reached legacy installer")}
    }
    if err:=os.WriteFile(path,[]byte(`{"agent":"pi","mfa":true}`),0600);err!=nil{t.Fatal(err)}
    if err:=refuseProductionLegacyManagement(reader);err!=nil{t.Fatal(err)}
}
func TestActiveServiceWithoutReadyIsNotReportedReady(t *testing.T){
    base,units:=discoveryFixture(t,"default",discoveryConfig{})
    flow:=serviceLifecycle{reader:managementReader{base:base,units:units,linux:true,owner:uint32(os.Getuid()),query:func(string,...string)([]byte,error){return nil,nil}},change:func(string,...string)error{return nil}}
    var out bytes.Buffer
    if err:=flow.apply("default","start",false,&out);err==nil||out.Len()!=0{t.Fatal("active service without ready was accepted")}
}
