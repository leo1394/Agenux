package main

import (
    "bytes"
    "io"
    "encoding/json"
    "net"
    "path/filepath"
    "sync/atomic"
    "time"
    "runtime"
    "os"
    "os/user"
    "testing"
)

func TestAccessRejectsRootAndForgedIdentity(t *testing.T){
    if systemPrincipalAccess(ingressPrincipal{UID:0,Username:"root"}){t.Fatal("root admitted")}
    if systemPrincipalAccess(ingressPrincipal{UID:uint32(os.Getuid()),Username:"not-the-peer-account"}){t.Fatal("forged identity admitted")}
}
func TestAuthorizedReaderChecksEveryNewRead(t *testing.T){
    allowed:=true
    reader:=authorizedReader{bytes.NewBufferString("firstsecond"),func()bool{return allowed}}
    buffer:=make([]byte,5)
    if n,err:=reader.Read(buffer);err!=nil||n!=5{t.Fatal(n,err)}
    allowed=false
    if n,err:=reader.Read(buffer);err==nil||n!=0{t.Fatal("revoked input forwarded",n,err)}
}
func TestAccessReaderPreservesEOF(t *testing.T){
    reader:=authorizedReader{bytes.NewReader(nil),func()bool{return false}}
    if n,err:=reader.Read(make([]byte,4));n!=0||err!=io.EOF{t.Fatal(n,err)}
}
func TestCurrentAccessMatchesSystemGroups(t *testing.T){
    account,err:=user.Current();if err!=nil{t.Fatal(err)}
    ids,err:=account.GroupIds();if err!=nil{t.Fatal(err)}
    expected:=false
    admin:="sudo";if runtime.GOOS=="darwin"{admin="admin"}
    for _,name:=range []string{admin,"agenux-access"}{
        group,err:=user.LookupGroup(name);if err!=nil{continue}
        for _,id:=range ids{if id==group.Gid{expected=true}}
    }
    if os.Getuid()==0{expected=false}
    if systemPrincipalAccess(ingressPrincipal{UID:uint32(os.Getuid()),Username:account.Username})!=expected{t.Fatal("membership mismatch")}
}

func TestIngressRevocationStopsExistingChannel(t *testing.T){
    dir,err:=os.MkdirTemp("","ag-revoke-");if err!=nil{t.Fatal(err)};defer os.RemoveAll(dir)
    os.Chmod(dir,0700)
    backend:=filepath.Join(dir,"backend.sock")
    listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:backend,Net:"unix"});if err!=nil{t.Fatal(err)};defer listener.Close();os.Chmod(backend,0600)
    listener.SetDeadline(time.Now().Add(5*time.Second))
    public,err:=net.ListenUnix("unix",&net.UnixAddr{Name:filepath.Join(dir,"public.sock"),Net:"unix"});if err!=nil{t.Fatal(err)};defer public.Close()
    account,_:=user.Current()
    data,_:=json.Marshal(map[string]any{"principals":[]ingressPrincipal{{UID:uint32(os.Getuid()),Username:account.Username,ID:"12345678-1234-1234-1234-123456789abc"}}})
    mapping:=filepath.Join(dir,"principals.json");os.WriteFile(mapping,data,0600)
    client,err:=net.DialUnix("unix",nil,public.Addr().(*net.UnixAddr));if err!=nil{t.Fatal(err)};defer client.Close()
    peer,err:=public.AcceptUnix();if err!=nil{t.Fatal(err)}
    var permitted atomic.Bool;permitted.Store(true)
    finished:=make(chan struct{})
    go func(){forwardPrincipalAuthorized(peer,backend,mapping,func(ingressPrincipal)bool{return permitted.Load()});close(finished)}()
    upstream,err:=listener.AcceptUnix();if err!=nil{t.Fatal(err)};defer upstream.Close()
    var frame map[string]any
    upstream.SetReadDeadline(time.Now().Add(5*time.Second))
    if err=json.NewDecoder(upstream).Decode(&frame);err!=nil{t.Fatal(err)}
    permitted.Store(false)
    client.Write([]byte("must-not-be-forwarded"))
    buffer:=make([]byte,64)
    if n,err:=upstream.Read(buffer);n!=0||err==nil{t.Fatal("revoked request reached backend",n,err)}
    select{case <-finished:case <-time.After(4*time.Second):t.Fatal("revoked channel not closed")}
}
