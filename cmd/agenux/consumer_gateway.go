package main

import (
    security "agenux-cli/consumersecurity"
    consumerhttp "agenux-cli/internal/transport/https"
    "bytes"
    "encoding/json"
    "errors"
    "fmt"
    "os"
    "path/filepath"
    "syscall"
)

type gatewayFile struct{
    lock *os.File
    path string
    g gatewaySettings
    before,current []byte
    changed bool
}

func lockGateway(resource string,replace,create bool)(*gatewayFile,error){
    path:=gatewayPath(resource)
    dir:=filepath.Dir(path)
    if create{if err:=os.MkdirAll(dir,0700);err!=nil{return nil,err}}
    st,err:=os.Lstat(dir)
    if err!=nil||!st.IsDir()||st.Mode().Perm()&0022!=0||int(st.Sys().(*syscall.Stat_t).Uid)!=os.Geteuid(){
        return nil,errors.New("use a private configuration directory owned by this account")
    }
    // The Router briefly locks the socket parent during startup. That parent
    // may also contain gateway.json, so keep the transaction lock separate.
    name:=filepath.Join(dir,".gateway.lock")
    if err=os.Mkdir(name,0700);err!=nil&&!os.IsExist(err){return nil,err}
    fd,err:=syscall.Open(name,syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC,0)
    if err!=nil{return nil,err}
    lock:=os.NewFile(uintptr(fd),name)
    st,err=lock.Stat()
    if err!=nil||st.Mode().Perm()!=0700||int(st.Sys().(*syscall.Stat_t).Uid)!=os.Geteuid(){
        lock.Close();return nil,errors.New("expected a private gateway lock directory owned by this account")
    }
    if err=syscall.Flock(fd,syscall.LOCK_EX|syscall.LOCK_NB);err!=nil{lock.Close();return nil,fmt.Errorf("cannot lock gateway: %w",err)}
    g,before,err:=gatewayBefore(path,replace)
    if err!=nil{lock.Close();return nil,err}
    return &gatewayFile{lock:lock,path:path,g:g,before:before,current:before},nil
}

func(f *gatewayFile)syncDir()error{
    dir,err:=os.Open(filepath.Dir(f.path));if err!=nil{return err}
    defer dir.Close()
    return dir.Sync()
}

func(f *gatewayFile)check()error{
    _,now,err:=gatewayBefore(f.path,true)
    if err!=nil||!bytes.Equal(f.current,now){return errors.New("gateway changed during operation, refusing to overwrite it")}
    return nil
}

func(f *gatewayFile)backup(out *os.File)error{
    if f.before==nil{return nil}
    tmp,err:=os.CreateTemp(filepath.Dir(f.path),".gateway-backup-*");if err!=nil{return err}
    defer tmp.Close()
    if _,err=tmp.Write(f.before);err!=nil{return err}
    if err=tmp.Sync();err!=nil{return err}
    if err=f.syncDir();err!=nil{return err}
    fmt.Fprintln(out,"Gateway backup:",tmp.Name())
    return nil
}

func(f *gatewayFile)write(raw []byte)error{
    if err:=f.check();err!=nil{return err}
    if raw==nil{
        if err:=os.Remove(f.path);err!=nil{return err}
    }else{
        tmp,err:=os.CreateTemp(filepath.Dir(f.path),".gateway-*");if err!=nil{return err}
        defer os.Remove(tmp.Name())
        defer tmp.Close()
        if _,err=tmp.Write(raw);err!=nil{return err}
        if err=tmp.Sync();err!=nil{return err}
        if err=tmp.Close();err!=nil{return err}
        if err=f.check();err!=nil{return err}
        if f.current==nil{
            if err=os.Link(tmp.Name(),f.path);err!=nil{return err}
            if err=os.Remove(tmp.Name());err!=nil{return err}
        }else if err=os.Rename(tmp.Name(),f.path);err!=nil{return err}
    }
    f.changed=true
    f.current=raw
    return f.syncDir()
}

func(f *gatewayFile)install(origin string,c consumerhttp.Config)error{
    local:=f.g.Service
    if origin!=""{local.Origin=origin}
    if local.Origin==""{return errors.New("missing gateway origin")}
    bound:=struct{
        security.Service
        NodeID string `json:",omitempty"`
        Issuer string `json:",omitempty"`
        Audience string `json:",omitempty"`
        IntrospectionURL string `json:",omitempty"`
        Secret string
        ConsoleTenants []string
        AuthorizationEvents bool
        AgentStatusSocket string `json:",omitempty"`
    }{local,c.NodeID,c.Issuer,c.Audience,c.IntrospectionURL,c.Secret,c.ConsoleTenants,c.AuthorizationEvents,f.g.AgentStatusSocket}
    raw,err:=json.MarshalIndent(bound,"","  ");if err!=nil{return err}
    return f.write(append(raw,'\n'))
}

func(f *gatewayFile)restore()error{
    if !f.changed{return f.check()}
    return f.write(f.before)
}
