package main

import (
    "encoding/json"
    "net"
    "os"
    "os/user"
    "path/filepath"
    "testing"
)

func TestPrincipalMapping(t *testing.T){
    dir:=t.TempDir();os.Chmod(dir,0700);path:=filepath.Join(dir,"principals.json")
    account,err:=user.Current();if err!=nil{t.Fatal(err)}
    p:=ingressPrincipal{UID:uint32(os.Getuid()),Username:account.Username,ID:"12345678-1234-1234-1234-123456789abc"}
    write:=func(rows []ingressPrincipal){data,_:=json.Marshal(map[string]any{"principals":rows});if err:=os.WriteFile(path,data,0600);err!=nil{t.Fatal(err)}}
    write([]ingressPrincipal{p})
    if _,err=readPrincipals(path);err!=nil{t.Fatal(err)}
    write([]ingressPrincipal{p,p});if _,err=readPrincipals(path);err==nil{t.Fatal("duplicate accepted")}
    p.Username="nonexistent-agenux-account";write([]ingressPrincipal{p});if _,err=readPrincipals(path);err==nil{t.Fatal("account mismatch accepted")}
}
func TestIngressPeerFrame(t *testing.T){
    dir:=t.TempDir();os.Chmod(dir,0700)
    backend:=filepath.Join(dir,"backend.sock")
    listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:backend,Net:"unix"});if err!=nil{t.Fatal(err)};defer listener.Close();os.Chmod(backend,0600)
    public,err:=net.ListenUnix("unix",&net.UnixAddr{Name:filepath.Join(dir,"public.sock"),Net:"unix"});if err!=nil{t.Fatal(err)};defer public.Close()
    account,_:=user.Current()
    data,_:=json.Marshal(map[string]any{"principals":[]ingressPrincipal{{UID:uint32(os.Getuid()),Username:account.Username,ID:"12345678-1234-1234-1234-123456789abc"}}})
    mapping:=filepath.Join(dir,"principals.json");os.WriteFile(mapping,data,0600)
    client,err:=net.DialUnix("unix",nil,public.Addr().(*net.UnixAddr));if err!=nil{t.Fatal(err)};defer client.Close()
    peer,err:=public.AcceptUnix();if err!=nil{t.Fatal(err)}
    go forwardPrincipal(peer,backend,mapping)
    upstream,err:=listener.AcceptUnix();if err!=nil{t.Fatal(err)};defer upstream.Close()
    var frame struct{Principal struct{ID string;Username string}}
    if err=json.NewDecoder(upstream).Decode(&frame);err!=nil{t.Fatal(err)}
    if frame.Principal.Username!=account.Username||frame.Principal.ID!="12345678-1234-1234-1234-123456789abc"{t.Fatal("incorrect trusted identity")}
}
