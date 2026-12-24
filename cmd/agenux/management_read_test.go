package main

import (
    "bytes"
    "errors"
    "os"
    "os/exec"
    "strconv"
    "path/filepath"
    "strings"
    "testing"
)

func TestManagementInventoryUsesRegisteredNamesAndOnlyPublicFields(t *testing.T){
    base,units:=discoveryFixture(t,"default",discoveryConfig{Agent:"pi",Transport:"subsystem",MFA:true})
    addDiscoveryFixture(t,base,units,"opencode-main",discoveryConfig{Agent:"opencode",Transport:"stdio"})
    os.WriteFile(filepath.Join(base,"ready"),nil,0600)
    os.Mkdir(filepath.Join(base,"instances","unregistered"),0700)
    os.Symlink(base,filepath.Join(base,"instances","symlink"))
    calls:=0
    m:=managementReader{base:base,units:units,linux:true,owner:uint32(os.Getuid()),query:func(command string,args ...string)([]byte,error){
        calls++;if command!="/usr/bin/systemctl"||len(args)!=3||args[1]!="--quiet"{t.Fatalf("unexpected invocation: %s %v",command,args)}
        return nil,nil
    }}
    rows,err:=m.rows();if err!=nil||len(rows)!=2||calls!=4{t.Fatal(rows,err,calls)}
    if rows[0].Name!="default"||rows[0].State!="running"||rows[0].MFA==nil||!*rows[0].MFA{t.Fatal(rows[0])}
    if rows[1].Name!="opencode-main"||rows[1].State!="starting/unhealthy"||*rows[1].Agent!="opencode"{t.Fatal(rows[1])}
    var out bytes.Buffer
    if err=m.status("default",&out);err!=nil{t.Fatal(err)}
    if !strings.Contains(out.String(),"State: running\n")||!strings.Contains(out.String(),"MFA: enabled\n"){t.Fatal(out.String())}
}
func TestManagementInventoryRejectsConfigSymlinksAndDoesNotHideQueryFailure(t *testing.T){
    base,units:=discoveryFixture(t,"default",discoveryConfig{Agent:"pi"})
    m:=managementReader{base:base,units:units,linux:true,owner:uint32(os.Getuid()),query:func(string,...string)([]byte,error){return nil,errors.New("synthetic query failure")}}
    rows,err:=m.rows();if err!=nil||len(rows)!=1||rows[0].Error==""||rows[0].State!="unknown"{t.Fatal(rows,err)}
    config:=filepath.Join(base,"config.json");os.Rename(config,config+".saved");os.Symlink(config+".saved",config)
    rows,err=m.rows();if err!=nil||rows[0].Error==""||rows[0].Agent!=nil{t.Fatal(rows,err)}
    if _,_,_,err=m.paths("../other");err==nil{t.Fatal("accepted unsafe name")}
    if _,_,_,err=m.paths("discover");err==nil{t.Fatal("accepted reserved name")}
}
func TestManagementMacBootLabelsAndBoundedOutput(t *testing.T){
    m:=managementReader{query:func(command string,args ...string)([]byte,error){
        if command!="/bin/launchctl"||strings.Join(args," ")!="print-disabled system"{t.Fatal(command,args)}
        return []byte(`"dev.agenux.subsystem.other" => true
"dev.agenux.subsystem" => false`),nil
    }}
    if enabled,err:=m.boot("dev.agenux.subsystem");err!=nil||!enabled{t.Fatal(enabled,err)}
    if enabled,err:=m.boot("dev.agenux.subsystem.other");err!=nil||enabled{t.Fatal(enabled,err)}
    var output managementOutput
    if _,err:=output.Write(make([]byte,65536));err!=nil{t.Fatal(err)}
    if _,err:=output.Write([]byte("x"));err==nil||len(output.data)!=65536{t.Fatal("unbounded output")}
}

func TestManagementRejectsNonRegularUnitAndUntrustedReadiness(t *testing.T){
    base,units:=discoveryFixture(t,"default",discoveryConfig{})
    m:=managementReader{base:base,units:units,linux:true,owner:uint32(os.Getuid()),query:func(string,...string)([]byte,error){return nil,nil}}
    unit:=filepath.Join(units,"agenux.service")
    os.Remove(unit);os.Mkdir(unit,0700)
    if _,err:=m.inspect("default");err==nil{t.Fatal("accepted directory as unit")}
    os.Remove(unit);os.WriteFile(unit,nil,0600)
    os.Symlink(filepath.Join(base,"config.json"),filepath.Join(base,"ready"))
    if _,err:=m.inspect("default");err==nil{t.Fatal("accepted symlink readiness")}
}

func TestManagementQueryFailureIsNotStopped(t *testing.T){
    for _,row:=range []struct{linux bool;code int;known bool}{{true,3,true},{true,4,true},{true,1,false},{false,113,true},{false,1,false},{false,127,false}}{
        failure:=exec.Command("/bin/sh","-c","exit "+strconv.Itoa(row.code)).Run()
        m:=managementReader{linux:row.linux,query:func(string,...string)([]byte,error){return nil,failure}}
        active,err:=m.running("synthetic")
        if active||(err==nil)!=row.known{t.Fatal(row,active,err)}
    }
}

func TestInstanceTableAlignsMixedNameLengths(t *testing.T){
    pi,opencode,transport,on:="pi","opencode","subsystem",true
    rows:=[]serviceInspection{
        {Name:"default",Agent:&pi,Transport:&transport,State:"running",MFA:&on,Boot:&on},
        {Name:"opencode-main",Agent:&opencode,Transport:&transport,State:"running",MFA:&on,Boot:&on},
    }
    var out bytes.Buffer
    if err:=writeInstanceTable(&out,rows);err!=nil{t.Fatal(err)}
    want:="NAME           AGENT     TRANSPORT  STATE    MFA  BOOT\n"+
          "default        pi        subsystem  running  on   on\n"+
          "opencode-main  opencode  subsystem  running  on   on\n"
    if out.String()!=want{t.Fatalf("unexpected table:\n%s",out.String())}
}
