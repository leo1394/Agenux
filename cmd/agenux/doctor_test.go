package main

import (
    "bytes"
    "encoding/json"
    "os"
    "path/filepath"
    "strings"
    "testing"
)

func TestLocalDoctor(t *testing.T){
    home:=t.TempDir()
    t.Setenv("HOME",home)
    t.Setenv("XDG_CONFIG_HOME",filepath.Join(home,"config"))
    t.Setenv("AGENUX_HOME",filepath.Join(home,"state"))
    t.Setenv("PATH",home)
    path,err:=poolPath(nil);if err!=nil{t.Fatal(err)}
    var out bytes.Buffer
    if localDoctor([]string{"extra"},&out)==nil{t.Fatal("accepted invalid arguments")}
    for _,installed:=range []bool{false,true}{
        if installed{
            for _,file:=range []string{path,localPiEntry(os.Getenv("AGENUX_HOME")),filepath.Join(home,"bun")}{
                if err=os.MkdirAll(filepath.Dir(file),0700);err!=nil{t.Fatal(err)}
                if err=os.WriteFile(file,[]byte("not-for-output"),0700);err!=nil{t.Fatal(err)}
            }
        }
        out.Reset()
        if err=localDoctor(nil,&out);err!=nil{t.Fatal(err)}
        var result struct{Scope string;PiEntryPresent,BunOnPath,DefaultConsumerConfigPresent bool}
        if err=json.Unmarshal(out.Bytes(),&result);err!=nil{t.Fatal(err)}
        if result.Scope!="local"||result.PiEntryPresent!=installed||result.BunOnPath!=installed||result.DefaultConsumerConfigPresent!=installed{t.Fatal(out.String())}
        if strings.Contains(out.String(),"not-for-output")||strings.Contains(out.String(),"agenux runtime install")==installed{t.Fatal(out.String())}
    }
}

func TestNoLegacyCommandFallback(t *testing.T){
    t.Setenv("PATH",t.TempDir())
    for _,cmd:=range []string{"serve","unknown-command"}{
        if err:=run([]string{cmd});err==nil||!strings.Contains(err.Error(),"agenux "){t.Fatal(cmd,err)}
    }
}

func TestLocalDoctorRestrictedDirectory(t *testing.T){
    if os.Geteuid()==0{t.Skip("requires an unprivileged account")}
    home:=t.TempDir()
    t.Setenv("HOME",home)
    t.Setenv("XDG_CONFIG_HOME",filepath.Join(home,"config"))
    t.Setenv("AGENUX_HOME","")
    t.Setenv("PATH",home)
    resource,err:=poolPath(nil);if err!=nil{t.Fatal(err)}
    piDir:=filepath.Join(home,".agenux")
    configDir:=filepath.Dir(resource)
    for _,dir:=range []string{piDir,configDir}{
        if err=os.MkdirAll(dir,0700);err!=nil{t.Fatal(err)}
        defer os.Chmod(dir,0700)
    }
    for _,restricted:=range []string{piDir,configDir}{
        if err=os.Chmod(restricted,0);err!=nil{t.Fatal(err)}
        var out bytes.Buffer
        if err=localDoctor(nil,&out);err!=nil{t.Fatal(err)}
        if err=os.Chmod(restricted,0700);err!=nil{t.Fatal(err)}
        var report map[string]any
        if err=json.Unmarshal(out.Bytes(),&report);err!=nil{t.Fatal(err)}
        for key,dir:=range map[string]string{"piEntryPresent":piDir,"defaultConsumerConfigPresent":configDir}{
            value,ok:=report[key]
            if !ok||dir==restricted&&value!=nil||dir!=restricted&&value!=false{t.Fatal(out.String())}
        }
        if !strings.Contains(out.String(),"Permission denied")||strings.Contains(out.String(),home){t.Fatal(out.String())}
        if restricted==piDir&&strings.Contains(out.String(),"agenux runtime install"){t.Fatal("claimed restricted Pi entry was absent")}
    }
}
