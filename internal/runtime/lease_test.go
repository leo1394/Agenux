package agentruntime

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "os"
    "path/filepath"
    "syscall"
    "testing"
)

func TestTextRuntimeSelectionAndLease(t *testing.T){
    r:=RuntimeRevisions{Root:t.TempDir(),Native:adapter.Profile{Type:"opencode"}}
    for _,v:=range []string{"1.0.0","1.1.0"}{
        if err:=os.Mkdir(filepath.Join(r.Root,v),0755);err!=nil{t.Fatal(err)}
    }
    if err:=r.activate(deployedVersion,"1.0.0");err!=nil{t.Fatal(err)}
    info,err:=os.Stat(filepath.Join(r.Root,"selection.json"))
    if err!=nil||info.Mode().Perm()!=0644{t.Fatal("unreadable selection",err)}
    if err=AtomicRuntimeFile(filepath.Join(r.Root,"private"),[]byte("1.0.0"));err!=nil{t.Fatal(err)}
    info,err=os.Stat(filepath.Join(r.Root,"private"))
    if err!=nil||info.Mode().Perm()!=0600{t.Fatal("private metadata exposed")}
    f,err:=r.reader("1.0.0",syscall.LOCK_SH);if err!=nil{t.Fatal(err)}
    defer f.Close()
    if err=r.activate("1.0.0","1.1.0");err!=nil{t.Fatal(err)}
    status,err:=r.Status()
    if err!=nil||status.Active!="1.1.0"||len(status.InUse)!=1||status.InUse[0]!="1.0.0"{t.Fatal(status,err)}
    f.Close()
    if err=r.activate(status.Active,status.Previous);err!=nil{t.Fatal(err)}
    status,err=r.Status()
    if err!=nil||status.Active!="1.0.0"||len(status.InUse)!=0{t.Fatal(status,err)}
    if _,_,err=r.Acquire("task",identity.Consumer);err==nil{t.Fatal("text runtime acquired a task")}
    if _,_,err=r.Acquire("",identity.Consumer);err==nil{t.Fatal("untrusted version root")}
}

func TestRuntimeAdmissionByRealm(t *testing.T){
    r:=RuntimeRevisions{Native:adapter.Profile{Type:"pi",PiEntry:"/native/pi.js"}}
    for _,tc:=range []struct{realm identity.Realm;key string;ok bool}{
        {identity.Personal,"",true},{identity.Personal,"task",false},
        {identity.Delegated,"task",true},{identity.Delegated,"",false},
        {identity.Consumer,"",false},{identity.Consumer,"task",false},{0,"",false},
    }{
        entry,release,err:=r.Acquire(tc.key,tc.realm)
        release()
        if (err==nil)!=tc.ok{t.Fatal(tc,err)}
        if tc.realm==identity.Consumer&&entry!=""{t.Fatal("native path leaked")}
        if tc.ok&&tc.realm!=identity.Consumer&&entry!=r.Native.PiEntry{t.Fatal("lost deployed version")}
    }
    if _,_,err:=(RuntimeRevisions{}).Acquire("",identity.Consumer);err==nil{t.Fatal("unbound consumer runtime")}
    r.Native.Type="codex"
    if _,release,err:=r.Acquire("task",identity.Delegated);err!=nil{t.Fatal(err)}else{release()}
    r.Native.Type="claude-code"
    for _,realm:=range []identity.Realm{identity.Consumer,identity.Delegated}{
        if _,_,err:=r.Acquire("",realm);err==nil{t.Fatal("invalid consumer or missing task key")}
    }
}
