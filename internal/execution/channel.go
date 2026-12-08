//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/identity"
    "context"
    "crypto/rand"
    "crypto/subtle"
    "encoding/hex"
    "encoding/json"
    "errors"
    "io"
    "net"
    "net/http"
    "os"
    "path/filepath"
    "strings"
    "sync"
    "syscall"
    "time"
)

var ErrChannel=errors.New("INVALID_RUN_CHANNEL")
type ToolRequest struct{Name string `json:"name"`;Arguments map[string]any `json:"arguments"`}
type ToolResult struct{Content []map[string]any `json:"content"`;IsError bool `json:"isError,omitempty"`}
type ToolDispatch func(context.Context,string,ToolRequest)(ToolResult,error)
type RunChannel struct{
    directory,path,token string
    server *http.Server
    cancel context.CancelFunc
    once sync.Once
    done chan struct{}
    binding chan struct{}
    bindMu sync.Mutex
    job *Managed
}
type runPeerKey struct{}
// NewRunChannel is an execution-only endpoint, not A2X. Kernel UID and a fresh
// per-run bearer are both mandatory. It is permanently bound to this Managed
// object; a caller cannot select a different session/run in request content.
func NewRunChannel(root string,uid uint32,job *Managed,names []string,dispatch ToolDispatch)(*RunChannel,error){
    if job==nil||job.Snapshot().Finished{return nil,ErrChannel}
    ch,err:=prepareRunChannel(root,uid,names,dispatch);if err!=nil{return nil,err};if err=ch.bind(job);err!=nil{ch.Close();return nil,err};return ch,nil
}
func prepareRunChannel(root string,uid uint32,names []string,dispatch ToolDispatch)(*RunChannel,error){
    if !filepath.IsAbs(root)||len(names)>64{return nil,ErrChannel}
    allowed:=map[string]bool{};for _,name:=range names{if name==""||len(name)>64||allowed[name]{return nil,ErrChannel};allowed[name]=true}
    directory,err:=os.MkdirTemp(root,"agenux-run-");if err!=nil{return nil,err}
    cleanup:=func(){os.Remove(filepath.Join(directory,"tool.sock"));os.Remove(directory)}
    // Only the controller can create/remove entries. Execution users can reach
    // the socket but neither inspect controller secrets nor replace the socket.
    if err=os.Chmod(directory,0711);err!=nil{cleanup();return nil,err}
    path:=filepath.Join(directory,"tool.sock");listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:path,Net:"unix"});if err!=nil{cleanup();return nil,err}
    if err=os.Chmod(path,0666);err!=nil{listener.Close();cleanup();return nil,err}
    var secret [32]byte;if _,err=rand.Read(secret[:]);err!=nil{listener.Close();cleanup();return nil,err}
    ctx,cancel:=context.WithCancel(context.Background())
    ch:=&RunChannel{directory:directory,path:path,token:hex.EncodeToString(secret[:]),cancel:cancel,done:make(chan struct{}),binding:make(chan struct{})}
    server:=&http.Server{ReadHeaderTimeout:5*time.Second,ReadTimeout:10*time.Second,WriteTimeout:65*time.Second,IdleTimeout:5*time.Second,MaxHeaderBytes:4096}
    server.BaseContext=func(net.Listener)context.Context{return ctx}
    server.ConnContext=func(ctx context.Context,conn net.Conn)context.Context{
        valid:=false
        if unix,ok:=conn.(interface{SyscallConn()(syscall.RawConn,error)});ok{if raw,err:=unix.SyscallConn();err==nil{var peer uint32;var lookup error;err=raw.Control(func(fd uintptr){peer,lookup=identity.PeerUID(int(fd))});valid=err==nil&&lookup==nil&&peer==uid}}
        if !valid{conn.Close()};return context.WithValue(ctx,runPeerKey{},valid)
    }
    server.Handler=http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        authorization:=r.Header.Get("Authorization");bearer:=strings.TrimPrefix(authorization,"Bearer ")
        if !strings.HasPrefix(authorization,"Bearer ")||r.Context().Value(runPeerKey{})!=true||subtle.ConstantTimeCompare([]byte(bearer),[]byte(ch.token))!=1||ctx.Err()!=nil{http.Error(w,"Run unavailable",403);return}
        select{case <-ch.binding:case <-r.Context().Done():return;case <-ctx.Done():return}
        job:=ch.job;if job.Snapshot().Finished{http.Error(w,"Run unavailable",403);return}
        if r.Method!="POST"||r.URL.RawQuery!=""{http.Error(w,"Invalid request",400);return}
        r.Body=http.MaxBytesReader(w,r.Body,65536)
        if r.URL.Path=="/ready"{
            data,err:=io.ReadAll(r.Body);if err!=nil||len(data)!=0{http.Error(w,"Invalid readiness",400);return};job.Ready();w.WriteHeader(200);return
        }
        if r.URL.Path!="/tool"||dispatch==nil{http.Error(w,"Tool unavailable",403);return}
        decoder:=json.NewDecoder(r.Body);decoder.DisallowUnknownFields();var request ToolRequest
        if decoder.Decode(&request)!=nil||decoder.Decode(new(any))!=io.EOF||!allowed[request.Name]||request.Arguments==nil{http.Error(w,"Invalid tool",400);return}
        call,err:=job.state.BeginTool();if err!=nil{http.Error(w,"Tool unavailable",409);return};defer call.Complete()
        toolCtx,stop:=context.WithTimeout(r.Context(),60*time.Second);defer stop()
        result,err:=dispatch(toolCtx,call.AttachmentID(),request)
        if err!=nil||toolCtx.Err()!=nil||ctx.Err()!=nil||job.Snapshot().Finished{http.Error(w,"Tool unavailable",503);return}
        data,err:=json.Marshal(result);if err!=nil||len(data)>65536{http.Error(w,"Tool result unavailable",503);return}
        w.Header().Set("Content-Type","application/json");w.Write(data)
    })
    ch.server=server
    go func(){defer close(ch.done);server.Serve(&channelListener{Listener:listener,slots:make(chan struct{},32)})}()
    go func(){select{case <-ch.binding:case <-ctx.Done():return};select{case <-ch.job.Done():ch.Close();case <-ctx.Done():}}()
    return ch,nil
}
// These values are delivered only through the launcher's typed run-channel
// fields; never publish them in agent.info, session metadata, logs or artifacts.
func (c *RunChannel) SocketPath()string{return c.path}
func (c *RunChannel) Token()string{return c.token}
func (c *RunChannel) Close(){c.once.Do(func(){c.cancel();c.server.Close();<-c.done;os.Remove(c.path);os.Remove(c.directory)})}

type channelListener struct{net.Listener;slots chan struct{}}
type channelConn struct{net.Conn;slots chan struct{};once sync.Once}
func (l *channelListener) Accept()(net.Conn,error){
    for{conn,err:=l.Listener.Accept();if err!=nil{return nil,err};select{case l.slots<-struct{}{}:return &channelConn{Conn:conn,slots:l.slots},nil;default:conn.Close()}}
}
func (c *channelConn) Close()error{err:=c.Conn.Close();c.once.Do(func(){<-c.slots});return err}
func (c *channelConn) SyscallConn()(syscall.RawConn,error){return c.Conn.(*net.UnixConn).SyscallConn()}

func (c *RunChannel) bind(job *Managed)error{
    c.bindMu.Lock();defer c.bindMu.Unlock();if job==nil||c.job!=nil||job.Snapshot().Finished{return ErrChannel};c.job=job;close(c.binding);return nil
}
