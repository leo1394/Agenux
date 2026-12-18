//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/adapter"
    "context"
    "net"
    "os"
    "path/filepath"
    "runtime"
    "testing"
    "time"
)
func socketTestRoot()string{
    if runtime.GOOS=="darwin"{return "/private/tmp"}
    return "/tmp"
}
func TestBrokerRejectsUnprivilegedEndpoint(t *testing.T){
    root,err:=os.MkdirTemp(socketTestRoot(),"ag-broker-");if err!=nil{t.Fatal(err)};defer os.RemoveAll(root)
    path:=filepath.Join(root,"s");listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:path,Net:"unix"});if err!=nil{t.Fatal(err)};defer listener.Close()
    ctx,cancel:=context.WithTimeout(context.Background(),time.Second);defer cancel()
    if _,err=DialIsolated(ctx,path,BrokerRequest{Version:1});err!=ErrIsolation{t.Fatal("unprivileged broker accepted",err)}
}
func TestBrokerRootPolicyRequiredBeforeRequests(t *testing.T){
    root,err:=os.MkdirTemp(socketTestRoot(),"ag-broker-");if err!=nil{t.Fatal(err)};defer os.RemoveAll(root)
    path:=filepath.Join(root,"s");listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:path,Net:"unix"});if err!=nil{t.Fatal(err)};defer listener.Close()
    conn,err:=net.DialUnix("unix",nil,listener.Addr().(*net.UnixAddr));if err!=nil{t.Fatal(err)};defer conn.Close()
    peer,err:=listener.AcceptUnix();if err!=nil{t.Fatal(err)}
    if err=ServeBrokerConnection(peer,nil);err!=ErrIsolation{t.Fatal(err)}
}
func TestIsolatedCreatorRejectsUnprivilegedBeforeCreation(t *testing.T){
    creator:=IsolatedOpenCodeCreator(filepath.Join(socketTestRoot(),"nonexistent-broker.sock"))
    _,err:=creator(context.Background(),adapter.Plan{Principal:"11111111-1111-4111-8111-111111111111",Session:"22222222-2222-4222-8222-222222222222"})
    if err!=ErrIsolation{t.Fatal("untrusted creator endpoint accepted",err)}
}
