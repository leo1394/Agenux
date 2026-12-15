package core

import (
    "context"
    "net"
    "os"
    "path/filepath"
    "testing"
    "time"
)
func TestListenerShutdownWaitsForAcceptedConnections(t *testing.T){
    for _,cancelContext:=range []bool{true,false}{t.Run(map[bool]string{true:"context",false:"listener"}[cancelContext],func(t *testing.T){
        server,_:=fixture(t);dir,err:=os.MkdirTemp("","ag-listener-");if err!=nil{t.Fatal(err)};defer os.RemoveAll(dir)
        listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:filepath.Join(dir,"s"),Net:"unix"});if err!=nil{t.Fatal(err)}
        ctx,cancel:=context.WithCancel(context.Background());defer cancel();done:=make(chan error,1);go func(){done<-server.ServeListener(ctx,listener)}()
        peer,err:=net.DialUnix("unix",nil,listener.Addr().(*net.UnixAddr));if err!=nil{t.Fatal(err)};defer peer.Close();initialized(t,rpc(peer))
        if cancelContext{cancel()}else{listener.Close()}
        select{case err:=<-done:if cancelContext&&err!=nil{t.Fatal(err)};case <-time.After(3*time.Second):t.Fatal("listener cleanup blocked")}
        server.mu.Lock();remaining:=server.peers.Count();server.mu.Unlock();if remaining!=0{t.Fatal("accepted connection remained after listener return")}
    })}
}
