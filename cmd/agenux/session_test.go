package main

import (
    _ "embed"
    "os/exec"
    "testing"
)

func TestLocalSessionClientCompiles(t *testing.T){
    cmd:=exec.Command("/usr/bin/python3","-c","import sys; compile(sys.stdin.read(),'<session-client>','exec')")
    input,err:=cmd.StdinPipe();if err!=nil{t.Fatal(err)}
    if err=cmd.Start();err!=nil{t.Fatal(err)}
    _,_=input.Write([]byte(localSessionClient));_=input.Close()
    if err=cmd.Wait();err!=nil{t.Fatal(err)}
}
func TestLocalSessionRejectsInvalidInstance(t *testing.T){
    t.Setenv("AGENUX_INSTANCE","../../bad")
    if sessionCommand([]string{"list"})==nil{t.Fatal("accepted instance traversal")}
}

// Historical Python implementation remains only as a regression fixture.
//go:embed session_client.py
var localSessionClient string

func TestLocalSessionHistoryAndRename(t *testing.T){
    a,e:=parseLocalAction([]string{"rename","id","发布 检查"})
    if e!=nil||a.id!="id"||a.title!="发布 检查"{t.Fatal(a,e)}
    a,e=parseLocalAction([]string{"history","id"})
    if e!=nil||a.id!="id"{t.Fatal(a,e)}
    for _,args:=range [][]string{{"rename","id"},{"history"},{"history","id","--control"}}{
        if _,e=parseLocalAction(args);e==nil{t.Fatal(args)}
    }
}
