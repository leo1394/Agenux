package a2x

import (
    "encoding/json"
    "errors"
    "io"
    "net"
    "os"
    "os/signal"
    "path/filepath"
    "syscall"
    "time"
)

type DiscoveryEntry struct{Name string `json:"name"`;Type string `json:"type"`;Status string `json:"status"`}
type DiscoveryResult struct{Version int `json:"version"`;Instances []DiscoveryEntry `json:"instances"`}

func DiscoveryPeer(peer *net.UnixConn,lookup func(uint32)(DiscoveryResult,error),peerUID func(int)(uint32,error)){
    defer peer.Close();peer.SetDeadline(time.Now().Add(20*time.Second))
    raw,err:=peer.SyscallConn();if err!=nil{return};var uid uint32;var credErr error
    if raw.Control(func(fd uintptr){uid,credErr=peerUID(int(fd))})!=nil||credErr!=nil{return}
    result,err:=lookup(uid);if err!=nil{return}
    data,err:=json.Marshal(result);if err!=nil||len(data)+1>65536{return}
    peer.Write(append(data,'\n'))
}
func ServeDiscovery(discoverySocket string,discoveryForUID func(uint32)(DiscoveryResult,error),peerUID func(int)(uint32,error),trustedDiscoveryPath func(string,uint32)error)error{
    if os.Geteuid()!=0{return errors.New("discovery service requires root")}
    if err:=trustedDiscoveryPath(filepath.Dir(discoverySocket),0);err!=nil{return err}
    if st,err:=os.Lstat(discoverySocket);err==nil{
        if st.Mode()&os.ModeSocket==0||st.Sys().(*syscall.Stat_t).Uid!=0{return errors.New("unsafe discovery socket")}
        probe,e:=net.DialTimeout("unix",discoverySocket,time.Second);if e==nil{probe.Close();return errors.New("discovery already running")}
        if err=os.Remove(discoverySocket);err!=nil{return err}
    }else if !os.IsNotExist(err){return err}
    listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:discoverySocket,Net:"unix"});if err!=nil{return err};defer listener.Close()
    if err=os.Chmod(discoverySocket,0666);err!=nil{return err}
    signals:=make(chan os.Signal,1);signal.Notify(signals,syscall.SIGTERM,syscall.SIGINT);defer signal.Stop(signals)
    done:=make(chan struct{});defer close(done)
    go func(){select{case <-signals:listener.Close();case <-done:}}()
    slots:=make(chan struct{},8)
    for{peer,err:=listener.AcceptUnix();if err!=nil{if errors.Is(err,net.ErrClosed){return nil};return err}
        select{case slots<-struct{}{}:go func(){defer func(){<-slots}();DiscoveryPeer(peer,discoveryForUID,peerUID)}();default:peer.Close()}
    }
}
func Discover(discoverySocket string,peerUID func(int)(uint32,error),trustedDiscoveryPath func(string,uint32)error,out io.Writer)error{
    if err:=trustedDiscoveryPath(filepath.Dir(discoverySocket),0);err!=nil{return errors.New("Agenux discovery service unavailable")}
    st,err:=os.Lstat(discoverySocket);if err!=nil||st.Mode()&os.ModeSocket==0||st.Sys().(*syscall.Stat_t).Uid!=0{return errors.New("Agenux discovery service unavailable")}
    conn,err:=net.DialTimeout("unix",discoverySocket,3*time.Second);if err!=nil{return errors.New("Agenux discovery service unavailable")};defer conn.Close()
    conn.SetDeadline(time.Now().Add(20*time.Second))
    raw,err:=conn.(*net.UnixConn).SyscallConn();if err!=nil{return err};var uid uint32;var credErr error
    if raw.Control(func(fd uintptr){uid,credErr=peerUID(int(fd))})!=nil||credErr!=nil||uid!=0{return errors.New("untrusted discovery service")}
    data,err:=io.ReadAll(io.LimitReader(conn,65537));if err!=nil||len(data)>65536{return errors.New("invalid discovery response")}
    var result DiscoveryResult;if json.Unmarshal(data,&result)!=nil||result.Version!=1||result.Instances==nil||len(result.Instances)>128{return errors.New("invalid discovery response")}
    return json.NewEncoder(out).Encode(result)
}
