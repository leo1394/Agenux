package consumerhttp

import (
    "agenux-cli/internal/core"
    "agenux-cli/internal/store"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "net"
    "net/http"
    "os"
    "path/filepath"
    "regexp"
    "syscall"
    "time"
)

// All participants run under one trusted OS account. Only immutable routing
// records and Unix sockets are shared. No tokens, grants or session contents.
type ServiceRoute struct{
    ID,Directory string
    Tags string
    Allocation *Allocation
}

var logicalID=regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

type routeBinding struct{
    ID,InstanceID,AgentType,StateDir,Pool string
}

// PoolIdentity stays stable across gateway address and certificate changes.
// The Router pins the trusted issuer and audience separately in this directory.
func PoolIdentity(dir string)string{
    sum:=sha256.Sum256([]byte("agenux-pool\x00"+dir))
    return "pool-"+hex.EncodeToString(sum[:])
}

func(b routeBinding)key()string{
    data,_:=json.Marshal(b)
    sum:=sha256.Sum256(data)
    return hex.EncodeToString(sum[:])
}

func socketName(dir,key string)string{return filepath.Join(dir,key[:32]+".sock")}

func privateDirectory(dir string)bool{
    real,err:=filepath.EvalSymlinks(dir)
    if err!=nil||!filepath.IsAbs(dir)||real!=dir||dir=="/"{return false}
    st,err:=os.Lstat(dir)
    return err==nil&&st.IsDir()&&st.Mode().Perm()==0700&&st.Sys().(*syscall.Stat_t).Uid==uint32(os.Getuid())
}

// The service already holds the state directory lock for its lifetime.
func pinState(root,key string)error{
    path:=filepath.Join(root,"consumer-route.json")
    var saved string
    err:=store.ReadJSON(path,128,&saved)
    if os.IsNotExist(err){return store.SaveJSON(path,key)}
    if err!=nil||saved!=key{return core.ErrConfig}
    return nil
}

// Writers serialize only index publication. Readers see the complete old or
// new file via rename. A collision must never replace another service's route.
func pinRoute(dir,name,key string)error{
    path:=filepath.Join(dir,name)
    var saved string
    err:=store.ReadJSON(path,128,&saved)
    if os.IsNotExist(err){
        lock,e:=os.Open(dir);if e!=nil{return e}
        defer lock.Close()
        if e=syscall.Flock(int(lock.Fd()),syscall.LOCK_EX);e!=nil{return e}
        err=store.ReadJSON(path,128,&saved)
        if os.IsNotExist(err){return store.SaveJSON(path,key)}
    }
    if err!=nil||saved!=key{return core.ErrConfig}
    return nil
}

func(b routeBinding)publish(dir,sid string)error{
    if !validID.MatchString(sid){return core.ErrConfig}
    return pinRoute(dir,"session-"+sid,b.key())
}

func ServeRouted(c Config,service *core.TextService,ready func()error)error{
    route:=c.Route
    if service==nil||route==nil||!logicalID.MatchString(route.ID)||!privateDirectory(route.Directory){return core.ErrConfig}
    root,id,kind:=service.RouteBinding()
    if !privateDirectory(root)||root==route.Directory{return core.ErrConfig}
    binding:=routeBinding{route.ID,id,kind,root,PoolIdentity(route.Directory)}
    dir:=route.Directory
    tags,err:=parseServiceTags(route.Tags);if err!=nil{return err}
    sock:=socketName(dir,tags.socketKey(route.Allocation.socketKey(binding.key())))
    if len(sock)>103{return core.ErrConfig}
    h,err:=consumerHandler(c,"",service);if err!=nil{return err}
    lock,err:=store.LockPrivateDir(filepath.Join(dir,"service-"+route.ID));if err!=nil{return err}
    defer lock.Close()
    if err=pinRoute(dir,"agent-"+route.ID,binding.key());err!=nil{return err}
    if err=pinState(root,binding.key());err!=nil{return err}
    if err=service.PrepareRoutes(func(sid string)error{return binding.publish(dir,sid)});err!=nil{return err}
    if st,e:=os.Lstat(sock);e==nil{
        if st.Mode()&os.ModeSocket==0{return core.ErrConfig}
        if err=os.Remove(sock);err!=nil{return err}
    }else if !os.IsNotExist(e){return e}
    listener,err:=net.Listen("unix",sock);if err!=nil{return err}
    defer listener.Close()
    if err=os.Chmod(sock,0600);err!=nil{return err}
    server:=&http.Server{Handler:h,ReadHeaderTimeout:5*time.Second,ReadTimeout:15*time.Second,IdleTimeout:30*time.Second,MaxHeaderBytes:16384}
    if m,ok:=h.(measuredHandler);ok{server.ConnState=m.ConnState}
    if ready!=nil{if err=ready();err!=nil{return err}}
    return server.Serve(listener)
}
