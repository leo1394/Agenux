package main

import (
    "agenux-cli/internal/identity"
    "encoding/json"
    "errors"
    "flag"
    "io"
    "net"
    "os"
    "os/signal"
    "path/filepath"
    "syscall"
    "time"
)

type ingressPrincipal = identity.Principal

func ownedPath(path string,kind os.FileMode,private bool)error{
    return identity.OwnedPath(path,kind,private)
}
func readPrincipals(path string)(map[uint32]ingressPrincipal,error){
    return identity.ReadPrincipals(path)
}
func forwardPrincipal(peer *net.UnixConn,backend,mapping string){
    forwardPrincipalAuthorized(peer,backend,mapping,principalAccess)
}
func forwardPrincipalAuthorized(peer *net.UnixConn,backend,mapping string,allowed func(ingressPrincipal)bool){
    defer peer.Close()
    raw,err:=peer.SyscallConn();if err!=nil{return}
    var uid uint32;var credentialError error
    if err=raw.Control(func(fd uintptr){uid,credentialError=peerUID(int(fd))});err!=nil||credentialError!=nil{return}
    principals,err:=readPrincipals(mapping);if err!=nil{return}
    p,ok:=principals[uid];if !ok||!allowed(p){return}
    if ownedPath(filepath.Dir(backend),os.ModeDir,true)!=nil||ownedPath(backend,os.ModeSocket,true)!=nil{return}
    conn,err:=net.DialTimeout("unix",backend,5*time.Second);if err!=nil{return}
    defer conn.Close()
    upstream:=conn.(*net.UnixConn)
    upstream.SetWriteDeadline(time.Now().Add(5*time.Second))
    frame:=map[string]any{"principal":map[string]string{"id":p.ID,"username":p.Username}}
    if json.NewEncoder(upstream).Encode(frame)!=nil{return}
    upstream.SetWriteDeadline(time.Time{})
    closed:=make(chan struct{});defer close(closed)
    go func(){
        ticker:=time.NewTicker(2*time.Second);defer ticker.Stop()
        for {select{
        case <-closed:return
        case <-ticker.C:if !allowed(p){peer.Close();upstream.Close();return}
        }}
    }()
    done:=make(chan struct{},1)
    go func(){io.Copy(upstream,authorizedReader{peer,func()bool{return allowed(p)}});upstream.CloseWrite();done<-struct{}{}}()
    io.Copy(peer,upstream)
    peer.Close();upstream.Close();<-done
}
func ingress(args []string)error{
    flags:=flag.NewFlagSet("ingress",flag.ContinueOnError)
    listen:=flags.String("listen","","public Unix socket")
    backend:=flags.String("backend","","private backend Unix socket")
    mapping:=flags.String("principals","","private principal map")
    if err:=flags.Parse(args);err!=nil{return err}
    if flags.NArg()!=0||!filepath.IsAbs(*listen)||!filepath.IsAbs(*backend)||!filepath.IsAbs(*mapping)||*listen==*backend{return errors.New("ingress requires distinct absolute paths")}
    if err:=ownedPath(filepath.Dir(*listen),os.ModeDir,false);err!=nil{return err}
    if _,err:=readPrincipals(*mapping);err!=nil{return err}
    if err:=ownedPath(filepath.Dir(*backend),os.ModeDir,true);err!=nil{return err}
    if err:=ownedPath(*backend,os.ModeSocket,true);err!=nil{return err}
    // Refuse existing sockets; operator removes stale endpoints after checking ownership.
    listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:*listen,Net:"unix"});if err!=nil{return err}
    defer listener.Close()
    if err=os.Chmod(*listen,0600);err!=nil{return err}
    signals:=make(chan os.Signal,1);signal.Notify(signals,syscall.SIGTERM,syscall.SIGINT);defer signal.Stop(signals)
    stopped:=make(chan struct{});defer close(stopped)
    go func(){select{case <-signals:listener.Close();case <-stopped:}}()
    slots:=make(chan struct{},128)
    for {
        peer,err:=listener.AcceptUnix()
        if err!=nil{if errors.Is(err,net.ErrClosed){return nil};return err}
        select{case slots<-struct{}{}:go func(){defer func(){<-slots}();forwardPrincipal(peer,*backend,*mapping)}();default:peer.Close()}
    }
}
