package main

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/transport"
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net"
    "os"
    "path/filepath"
    "runtime"
    "syscall"
    "time"
)

var errLocalProtocol=errors.New("Invalid local A2X response")
type localPacket struct{value map[string]json.RawMessage;err error}
type localRPC struct{peer *net.UnixConn;ctx context.Context;cancel context.CancelFunc;incoming chan localPacket;pending []map[string]json.RawMessage;pendingBytes int;sequence int;done chan struct{}}
func newLocalRPC(parent context.Context,peer *net.UnixConn)*localRPC{
    ctx,cancel:=context.WithCancel(parent);c:=&localRPC{peer:peer,ctx:ctx,cancel:cancel,incoming:make(chan localPacket,8),done:make(chan struct{})}
    go func(){defer close(c.done);reader:=transport.NewReader(peer);for{v,e:=reader.Read();select{case c.incoming<-localPacket{v,e}:case <-ctx.Done():return};if e!=nil{return}}}()
    go func(){<-ctx.Done();peer.Close()}();return c
}
func (c *localRPC) close(){c.cancel();c.peer.Close();<-c.done}
func (c *localRPC) send(method string,params any,id int)error{
    packet:=map[string]any{"jsonrpc":"2.0","method":method,"params":params};if id>0{packet["id"]=id}
    data,e:=json.Marshal(packet);if e!=nil||len(data)>1048576{return errLocalProtocol};data=append(data,'\n');c.peer.SetWriteDeadline(time.Now().Add(5*time.Second))
    for len(data)>0{n,e:=c.peer.Write(data);if e!=nil{return e};if n==0{return io.ErrShortWrite};data=data[n:]};return nil
}
func (c *localRPC) call(method string,params any,result any)error{
    c.sequence++;id:=c.sequence;if e:=c.send(method,params,id);e!=nil{return e};timer:=time.NewTimer(30*time.Second);defer timer.Stop()
    for{select{
    case <-c.ctx.Done():return c.ctx.Err()
    case <-timer.C:return errors.New("Local A2X request timed out")
    case packet:=<-c.incoming:
        if packet.err!=nil{return packet.err};v:=packet.value
        if len(v["method"])>0{
            if len(v["id"])>0{return errLocalProtocol};raw,_:=json.Marshal(v);if len(c.pending)>=4096||c.pendingBytes+len(raw)>1048576{return errors.New("Local terminal event backlog exceeded")};c.pendingBytes+=len(raw);c.pending=append(c.pending,v);continue
        }
        if string(v["id"])!=fmt.Sprint(id){return errLocalProtocol}
        if len(v["error"])>0{return fmt.Errorf("A2X request rejected: %s",method)}
        if len(v["result"])==0{return errLocalProtocol};if result==nil{return nil};if json.Unmarshal(v["result"],result)!=nil{return errLocalProtocol};return nil
    }}
}
func (c *localRPC) takePending()[]map[string]json.RawMessage{v:=c.pending;c.pending=nil;c.pendingBytes=0;return v}
type localIngressBinding struct{Version int `json:"version"`;Instance string `json:"instance"`;Socket string `json:"socket"`;UID *uint32 `json:"serviceUid"`}
func ingressBindingPath(instance string,binding localIngressBinding)(string,error){
    if !instanceNamePattern.MatchString(instance)||instance=="discover"||binding.Instance!=instance||binding.UID==nil{return "",errors.New("Invalid ingress identity")}
    suffix:="";if instance!="default"{suffix="-"+instance};path:="/usr/local/var/run/agenux-subsystem"+suffix+"/service.sock"
    if binding.Version==2{if *binding.UID!=0{return "",errors.New("Invalid production ingress identity")};path="/Library/Agenux/Run/"+instance+"/public.sock";if runtime.GOOS=="linux"{path="/run/agenux/"+instance+"/public.sock"}}else if binding.Version!=1{return "",errors.New("Invalid ingress version")}
    if binding.Socket!=path{return "",errors.New("Invalid ingress identity")};return path,nil
}
func localIngress(instance string)(*net.UnixConn,error){
    if !instanceNamePattern.MatchString(instance)||instance=="discover"{return nil,errors.New("Invalid ingress instance")}
    root,e:=filepath.EvalSymlinks("/etc");if e!=nil{return nil,e};directory:=filepath.Join(root,"agenux-endpoints")
    st,e:=os.Lstat(directory);if e!=nil{return nil,e};stat,ok:=st.Sys().(*syscall.Stat_t);if !ok||!st.IsDir()||stat.Uid!=0||st.Mode().Perm()&0022!=0{return nil,errors.New("Unsafe ingress identity directory")}
    fd,e:=syscall.Open(filepath.Join(directory,instance+".json"),syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0);if e!=nil{return nil,e};file:=os.NewFile(uintptr(fd),"ingress identity");defer file.Close()
    st,e=file.Stat();if e!=nil{return nil,e};stat,ok=st.Sys().(*syscall.Stat_t);if !ok||!st.Mode().IsRegular()||stat.Uid!=0||st.Mode().Perm()&0022!=0||st.Size()>4096{return nil,errors.New("Unsafe ingress identity")}
    var binding localIngressBinding
    decoder:=json.NewDecoder(io.LimitReader(file,4097));if decoder.Decode(&binding)!=nil||decoder.Decode(new(any))!=io.EOF{return nil,errors.New("Invalid ingress identity")}
    path,e:=ingressBindingPath(instance,binding);if e!=nil{return nil,e}
    for _,name:=range []string{filepath.Dir(path),path}{info,e:=os.Lstat(name);if e!=nil{return nil,e};s,ok:=info.Sys().(*syscall.Stat_t);if !ok||s.Uid!=*binding.UID||name!=path&&(!info.IsDir()||info.Mode().Perm()&0022!=0)||name==path&&info.Mode()&os.ModeType!=os.ModeSocket{return nil,errors.New("Unsafe public ingress")}}
    raw,e:=net.DialTimeout("unix",path,5*time.Second);if e!=nil{return nil,e};peer:=raw.(*net.UnixConn);control,e:=peer.SyscallConn();if e!=nil{peer.Close();return nil,e};var uid uint32;var peerErr error
    e=control.Control(func(fd uintptr){uid,peerErr=identity.PeerUID(int(fd))});if e!=nil||peerErr!=nil||uid!=*binding.UID{peer.Close();return nil,errors.New("Untrusted ingress peer")};return peer,nil
}
