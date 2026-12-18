package main

import (
    "os"
    "reflect"
    "strings"
    "testing"

    "github.com/creack/pty"
)

func TestHelpLayout(t *testing.T){
    for key,page:=range helpPages{
        path:=strings.Fields(key)
        plain,err:=renderHelp(path,false)
        if err!=nil||strings.Contains(plain,"\x1b")||!strings.Contains(plain,"\nUsage:\n")||!strings.Contains(plain,"\nFlags:\n"){t.Fatal(key,err)}
        colored,err:=renderHelp(path,true)
        if err!=nil{t.Fatal(err)}
        col:=-1
        for _,entry:=range page.commands{
            if entry.name==""{continue}
            name:="\x1b[92m"+entry.name+"\x1b[0m"
            if strings.Count(colored,"\n  "+name+" ")!=1{t.Fatal("missing highlighted command",key,entry.name)}
            colored=strings.Replace(colored,name,entry.name,1)
            offset:=strings.Index(plain,entry.description)
            if offset<0{t.Fatal("missing description",entry.name)}
            start:=offset-strings.LastIndex(plain[:offset],"\n")
            if col>=0&&col!=start{t.Fatal("misaligned descriptions",key,entry.name)}
            col=start
            if _,err:=renderHelp(append(path,entry.name),false);err!=nil{t.Fatal(err)}
        }
        if colored!=plain{t.Fatal("only the command names should change",key)}
    }
    text,_:=renderHelp(nil,false)
    for _,part:=range []string{"Usage:","Examples:","Available Commands:","Flags:",`Use "agenux [command] --help"`}{
        _,rest,ok:=strings.Cut(text,part)
        if !ok{t.Fatal("missing or misplaced",part)}
        text=rest
    }
}

func TestHelpTerminalColor(t *testing.T){
    master,slave,err:=pty.Open();if err!=nil{t.Fatal(err)}
    defer master.Close();defer slave.Close()
    r,w,err:=os.Pipe();if err!=nil{t.Fatal(err)}
    defer r.Close();defer w.Close()
    t.Setenv("TERM","xterm-256color")
    t.Setenv("NO_COLOR","")
    if helpColor(slave){t.Fatal("ignored NO_COLOR")}
    if err=os.Unsetenv("NO_COLOR");err!=nil{t.Fatal(err)}
    if !helpColor(slave)||helpColor(w){t.Fatal("wrong terminal detection")}
    t.Setenv("TERM","dumb")
    if helpColor(slave){t.Fatal("colored dumb terminal")}
}

func TestHelpDispatch(t *testing.T){
    for _,args:=range [][]string{nil,{"-h"},{"--help"},{"help"},{"help","--help"},{"help","consumer"},{"consumer","-h"},{"service","start","--help"},{"session","external","attach","-h"},{"runtime","install","--help"},{"-v"}}{
        rest,err:=commandArgs(args)
        if err!=nil||rest!=nil{t.Fatal(args,err)}
    }
    for _,args:=range [][]string{{"agent","--","--help"},{"agent","--","-v"},{"agent","run","-h"}}{
        rest,err:=commandArgs(args)
        if err!=nil||!reflect.DeepEqual(rest,args){t.Fatal("native flags intercepted",args,err)}
    }
    if _,err:=commandArgs([]string{"help","consumer","pool-worker"});err==nil{t.Fatal("exposed internal worker")}
}
