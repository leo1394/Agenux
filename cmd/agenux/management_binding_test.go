package main

import (
    "agenux-cli/internal/deployment"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "os"
    "path/filepath"
    "testing"
)
func TestManagementBindingPinsInstanceAndExactConfig(t *testing.T){
    base:=t.TempDir();release:=t.TempDir();owner:=uint32(os.Getuid());config:=filepath.Join(release,"config.json")
    raw:=[]byte(`{"Version":2,"Scope":"production","Core":{"InstanceName":"default"}}`+"\n");if err:=os.WriteFile(config,raw,0600);err!=nil{t.Fatal(err)};sum:=sha256.Sum256(raw)
    binding:=deployment.ManagementBinding{Version:1,Instance:"default",Config:config,ConfigSHA256:hex.EncodeToString(sum[:])};data,_:=json.Marshal(binding)
    if err:=os.WriteFile(filepath.Join(base,"production.json"),data,0600);err!=nil{t.Fatal(err)}
    got,err:=resolvedManagementBase(base,"default",owner);if err!=nil||got!=release{t.Fatal(got,err)}
    if _,err=resolvedManagementBase(base,"other",owner);err==nil{t.Fatal("rebound instance")}
    if err=os.WriteFile(config,append(raw,' '),0600);err!=nil{t.Fatal(err)}
    if _,err=resolvedManagementBase(base,"default",owner);err==nil{t.Fatal("changed pinned bytes accepted")}
    if err=os.Remove(config);err!=nil{t.Fatal(err)};if err=os.Symlink(filepath.Join(base,"config.json"),config);err!=nil{t.Fatal(err)}
    if _,err=resolvedManagementBase(base,"default",owner);err==nil{t.Fatal("symlink target accepted")}
}
func TestManagementBindingAbsentAllowsLegacyButMalformedRefuses(t *testing.T){
    base:=t.TempDir();owner:=uint32(os.Getuid());got,err:=resolvedManagementBase(base,"default",owner);if err!=nil||got!=base{t.Fatal(got,err)}
    if err=os.WriteFile(filepath.Join(base,"production.json"),[]byte(`{"Version":1}`),0600);err!=nil{t.Fatal(err)}
    if _,err=resolvedManagementBase(base,"default",owner);err==nil{t.Fatal("invalid binding fell back")}
}
