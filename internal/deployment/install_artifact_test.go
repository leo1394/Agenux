package deployment

import (
    "os"
    "path/filepath"
    "testing"
)
func TestArtifactDurableInstallRestoreAndAdministratorConflict(t *testing.T){
    root:=t.TempDir();os.Chmod(root,0700);source:=filepath.Join(root,"new");target:=filepath.Join(root,"unit");journal:=filepath.Join(root,"recovery")
    os.WriteFile(source,[]byte("new"),0600);os.WriteFile(target,[]byte("old"),0600)
    a:=InstallArtifact{Source:source,Target:target,SHA256:hashBytes([]byte("new")),PreviousSHA256:hashBytes([]byte("old")),Mode:0644};owner:=uint32(os.Geteuid())
    if err:=installArtifactOwned(a,journal,false,owner);err!=nil{t.Fatal(err)}
    if err:=installArtifactOwned(a,journal,false,owner);err!=nil{t.Fatal("idempotent retry",err)}
    os.WriteFile(target,[]byte("administrator edit"),0644)
    if err:=installArtifactOwned(a,journal,true,owner);err==nil{t.Fatal("overwrote administrator change")}
    os.WriteFile(target,[]byte("new"),0644)
    if err:=installArtifactOwned(a,journal,true,owner);err!=nil{t.Fatal(err)}
    data,_:=os.ReadFile(target);info,_:=os.Stat(target);if string(data)!="old"||info.Mode().Perm()!=0600{t.Fatal("restore mismatch")}
    if err:=installArtifactOwned(a,journal,true,owner);err!=nil{t.Fatal("idempotent recovery",err)}
}
func TestArtifactFreshTargetRemovalAndSymlinkRefusal(t *testing.T){
    root:=t.TempDir();os.Chmod(root,0700);source:=filepath.Join(root,"new");target:=filepath.Join(root,"endpoint");journal:=filepath.Join(root,"recovery");os.WriteFile(source,[]byte("new"),0600)
    a:=InstallArtifact{Source:source,Target:target,SHA256:hashBytes([]byte("new")),Mode:0600};owner:=uint32(os.Geteuid())
    if err:=installArtifactOwned(a,journal,false,owner);err!=nil{t.Fatal(err)}
    if err:=installArtifactOwned(a,journal,true,owner);err!=nil{t.Fatal(err)}
    if _,err:=os.Lstat(target);!os.IsNotExist(err){t.Fatal("new file retained")}
    os.Symlink(source,target)
    if err:=installArtifactOwned(a,journal,false,owner);err==nil{t.Fatal("symlink overwritten")}
}
