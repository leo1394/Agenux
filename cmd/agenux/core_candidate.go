package main

import (
    "agenux-cli/internal/core"
    "context"
    "encoding/json"
    "errors"
    "io"
    "net"
    "os"
    "os/signal"
    "syscall"
)

// The root supervisor passes a bound listener, immutable configuration and a
// readiness pipe. None are accepted as caller-supplied public protocol fields.
func coreCandidate()error{
    if os.Geteuid()==0{return errors.New("candidate core cannot run as root")}
    configFile:=os.NewFile(4,"candidate deployment");if configFile==nil{return core.ErrConfig};defer configFile.Close()
    st,err:=configFile.Stat();if err!=nil{return err};info,ok:=st.Sys().(*syscall.Stat_t)
    if !ok||!st.Mode().IsRegular()||info.Uid!=0||info.Nlink!=1||st.Mode().Perm()!=0600||st.Size()>65536{return core.ErrConfig}
    decoder:=json.NewDecoder(io.LimitReader(configFile,65537));decoder.DisallowUnknownFields();var config core.Runtime
    if decoder.Decode(&config)!=nil||decoder.Decode(new(any))!=io.EOF{return core.ErrConfig}
    source:=os.NewFile(3,"candidate listener");if source==nil{return core.ErrConfig}
    listener,err:=net.FileListener(source);source.Close();if err!=nil{return err};defer listener.Close()
    unix,ok:=listener.(*net.UnixListener);if !ok{return core.ErrConfig}
    ctx,cancel:=signal.NotifyContext(context.Background(),syscall.SIGINT,syscall.SIGTERM);defer cancel()
    config.Core.BuildVersion=version
    server,err:=core.OpenRuntimeCandidate(config);if err!=nil{return err};defer server.Close()
    ready:=os.NewFile(5,"candidate ready");if ready==nil{return core.ErrConfig};_,err=ready.Write([]byte{1});ready.Close();if err!=nil{return err}
    return server.ServeListener(ctx,unix)
}
