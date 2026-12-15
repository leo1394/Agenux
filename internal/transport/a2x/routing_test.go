package a2x

import (
    "encoding/json"
    "testing"
    "net"
    "path/filepath"
    "os"
)

func TestRequestRoute(t *testing.T){
    for _,tc:=range []struct{method,params string;want Route}{
        {"delegated.call",`{"method":"agent.bind"}`,BindNative},
        {"delegated.call",`{"method":"tasks.submit"}`,Tasks},
        {"delegated.call",`{"method":null}`,Tasks},
        {"session.open",`{"exclusive":true}`,Exclusive},
        {"session.open",`{"exclusive":false}`,Standard},
        {"session.recover","{}",Recover},{"session.rename","{}",Edit},
        {"task.send","{}",Turn},{"message/send","{}",Turn},
        {"grant.revoke","{}",Tasks},{"terminal.resize","{}",Terminal},
        {"agent.info","{}",Standard},
    }{
        r:=Request{Method:tc.method}
        if json.Unmarshal([]byte(tc.params),&r.Params)!=nil||r.Route()!=tc.want{t.Fatal(tc)}
    }
}

func TestPeerAdmissionShutdown(t *testing.T){
    dir,err:=os.MkdirTemp("","agx-pool-");if err!=nil{t.Fatal(err)};defer os.RemoveAll(dir)
    listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:filepath.Join(dir,"s"),Net:"unix"})
    if err!=nil{t.Fatal(err)};defer listener.Close()
    client,err:=net.DialUnix("unix",nil,listener.Addr().(*net.UnixAddr));if err!=nil{t.Fatal(err)};defer client.Close()
    peer,err:=listener.AcceptUnix();if err!=nil{t.Fatal(err)}
    var pool Connections
    release,err:=pool.Accept(peer);if err!=nil{t.Fatal(err)}
    if _,err=pool.Accept(peer);err!=ErrDuplicate||pool.Count()!=1{t.Fatal("duplicate admission")}
    pool.Close();release();pool.Wait()
    if _,err=pool.Accept(client);err!=net.ErrClosed||pool.Count()!=0{t.Fatal("closed pool accepted a peer")}
}
