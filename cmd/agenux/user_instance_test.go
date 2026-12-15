package main

import (
    "agenux-cli/internal/adapter"
    "encoding/json"
    "os"
    "path/filepath"
    "testing"
)

func TestUserInstanceRegistry(t *testing.T){
    dir,e:=filepath.EvalSymlinks(t.TempDir());if e!=nil{t.Fatal(e)}
    if e=os.Chmod(dir,0700);e!=nil{t.Fatal(e)}
    root:=filepath.Join(dir,"private")
    for _,name:=range []string{"user","state","work","home","sessions","runtime"}{
        if e=os.MkdirAll(filepath.Join(root,name),0700);e!=nil{t.Fatal(e)}
    }
    exe:=filepath.Join(root,"runtime","codex")
    if e=os.WriteFile(exe,[]byte("fixture"),0700);e!=nil{t.Fatal(e)}
    profile:=adapter.UserProfile{Type:"codex",Root:root,Executable:"runtime/codex"}
    path:=filepath.Join(dir,"another-name.json")
    data,_:=json.Marshal(profile)
    if e=os.WriteFile(path,data,0600);e!=nil{t.Fatal(e)}
    for _,n:=range []string{"default","discover","../another-name","unknown"}{
        if i,err:=readUserInstance(dir,n);i!=nil||err!=nil{t.Fatal("unexpected registration",n)}
    }
    i,e:=readUserInstance(dir,"another-name");if e!=nil||i==nil{t.Fatal("lookup failed",e)}
    if i.unit()!="agenux-instance@another-name.service"{t.Fatal(i.unit())}
    plan,e:=i.Plan("");if e!=nil||plan.Executable!=exe||plan.Directory!=filepath.Join(root,"work"){t.Fatal(e)}
    first:="00000000-0000-4000-8000-000000000001"
    second:="00000000-0000-4000-8000-000000000002"
    if e=os.WriteFile(filepath.Join(root,"home","config.toml"),nil,0600);e!=nil{t.Fatal(e)}
    a,e:=i.Plan(first);if e!=nil{t.Fatal(e)}
    b,e:=i.Plan(second);if e!=nil||a.Environment[1]==b.Environment[1]||a.Directory!=b.Directory{t.Fatal("wrong session scope",e)}
    if _,e=i.Plan("../outside");e==nil{t.Fatal("accepted unsafe ID")}
    if e=os.Chmod(path,0644);e!=nil{t.Fatal(e)}
    if _,e=readUserInstance(dir,"another-name");e==nil{t.Fatal("accepted public registration")}
    profile.Type="invalid"
    if profile.Validate()==nil{t.Fatal("accepted unknown adapter")}
    profile.Type="codex";profile.Executable="../runtime"
    if profile.Validate()==nil{t.Fatal("accepted traversal")}
}
