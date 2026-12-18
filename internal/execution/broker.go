//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/platform"
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "bytes"
    "context"
    "encoding/binary"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net"
    "os"
    "path/filepath"
    "sync"
    "syscall"
    "time"
)

const MaxNativeExecutions=32

// Broker traffic is private launcher IPC, not an A2X or CLI command surface.
// The root policy remains the authority; the requester cannot select UID/GID.
type BrokerRequest struct{Delegation *NativeRoute `json:",omitempty"`;Version int;Operation string;ProjectID string;Principal string;Session string;Plan adapter.Plan;Cols,Rows int;Run *RunSpec;Task *FixedTaskRequest;Before *int;External *ExternalRequest;Extension *ExtensionRequest;HistoryImport *HistoryImportRequest;PiTurn *PiTurnRequest;OpenCode *OpenCodeRequest}
func peerUID(conn *net.UnixConn)(uint32,error){
    raw,err:=conn.SyscallConn();if err!=nil{return 0,err};var uid uint32;var lookup error
    err=raw.Control(func(fd uintptr){uid,lookup=identity.PeerUID(int(fd))});if err!=nil{return 0,err};return uid,lookup
}
// ServeBrokerConnection owns one lifetime and no caller-supplied PID. The caller
// must bound listener connections. EOF is a controller-core failure and stops
// this execution; ordinary terminal detach never closes this broker channel.
func ServeBrokerConnection(conn *net.UnixConn,policy *IsolatedPolicy)error{
    if conn==nil{return ErrIsolation};defer conn.Close()
    if os.Geteuid()!=0||policy==nil{return ErrIsolation}
    uid,err:=peerUID(conn);if err!=nil||uid!=policy.controlUID{return ErrIsolation}
    conn.SetReadDeadline(time.Now().Add(5*time.Second))
    var length uint32;if binary.Read(conn,binary.BigEndian,&length)!=nil||length==0||length>524288{return ErrIsolation}
    data:=make([]byte,length);if _,err=io.ReadFull(conn,data);err!=nil{return ErrIsolation}
    var request BrokerRequest;decoder:=json.NewDecoder(bytes.NewReader(data));decoder.DisallowUnknownFields()
    if decoder.Decode(&request)!=nil||decoder.Decode(new(any))!=io.EOF||request.Version!=1{return ErrIsolation}
    capacity:=&policy.executionSlots
    policy,err=policy.routed(request);if err!=nil{return err}
    if request.Operation!="task"&&request.Task!=nil||request.Operation!="task"&&request.Operation!="pi-turn"&&request.Operation!="opencode"&&length>65536{return ErrIsolation}
    if request.Operation!="opencode"&&request.OpenCode!=nil{return ErrIsolation}
    if request.Operation!="history"&&request.Before!=nil{return ErrIsolation}
    if request.Operation!="external"&&request.Operation!="external-probe"&&request.External!=nil{return ErrIsolation}
    if request.Operation!="pi-turn"&&request.PiTurn!=nil{return ErrIsolation}
    if request.Operation!="history-import"&&request.HistoryImport!=nil{return ErrIsolation}
    if request.Operation=="history-import"&&request.HistoryImport!=nil&&!request.HistoryImport.Import{return serveHistoryImport(conn,policy,request)}
    if request.Operation!="extension"&&request.Extension!=nil{return ErrIsolation}
    if request.Operation=="extension"{return serveExtension(conn,policy,request)}
    if request.Operation=="external-probe"{return serveExternalProbe(conn,policy,request)}
    if request.Operation=="history"{return serveHistory(conn,policy,request)}
    if request.Operation=="project"{return serveProject(conn,policy,request)}
    if request.ProjectID!=""{return ErrIsolation}
    key:=request.Principal+":"+request.Session
    if request.Operation=="opencode"&&request.OpenCode!=nil&&request.OpenCode.Method=="history"{key+=":history"}
    release,err:=capacity.reserveExecution(key,MaxNativeExecutions);if err!=nil{return err};defer release()
    if request.Operation=="opencode"{return policy.serveOpenCode(conn,request,release)}
    if request.Operation=="pi-turn"{return policy.servePiTurn(conn,request,release)}
    if request.Operation=="history-import"{return serveHistoryImport(conn,policy,request)}
    if request.Operation=="task"{return serveTask(conn,policy,request,release)}
    if request.Operation=="create"{return serveCreate(conn,policy,request,release)}
    if request.Operation!=""&&request.Operation!="launch"&&request.Operation!="external"{return ErrIsolation}
    var child *LocalPTY
    if request.Operation=="external"{child,err=policy.startExternal(request)}else{child,err=policy.startRun(identity.Principal{ID:request.Principal},request.Session,request.Plan,request.Cols,request.Rows,request.Run)}
    if err!=nil{conn.SetWriteDeadline(time.Now().Add(time.Second));conn.Write([]byte{0});return ErrIsolation}
    defer func(){child.Stop();child.Wait()}()
    // Transfer a duplicate of the PTY master. No control config or credential
    // descriptor crosses the boundary. The root process retains wait/signal.
    conn.SetWriteDeadline(time.Now().Add(5*time.Second))
    n,_,err:=conn.WriteMsgUnix([]byte{1},syscall.UnixRights(int(child.control.Fd())),nil)
    if err!=nil||n!=1{return ErrIsolation}
    conn.SetReadDeadline(time.Time{})
    exited:=make(chan struct{})
    go func(){
        defer close(exited);waitErr:=child.Wait();code:=0
        var status interface{ExitCode()int;error};if waitErr!=nil{code=1;if errors.As(waitErr,&status){code=status.ExitCode()}}
        release();conn.SetWriteDeadline(time.Now().Add(5*time.Second));binary.Write(conn,binary.BigEndian,int32(code));conn.Close()
    }()
    defer func(){child.Stop();<-exited}()
    var command [1]byte
    for{if _,err=io.ReadFull(conn,command[:]);err!=nil{return nil}
        switch command[0]{case 'T':child.command.Process.Signal(syscall.SIGTERM);case 'K':child.Stop();default:return ErrIsolation}
    }
}

type RemotePTY struct{
    conn *net.UnixConn
    control,stream *os.File
    mu,writeMu sync.Mutex
    closed bool
    done chan struct{}
    result error
}
type remoteExit int
func (e remoteExit) Error()string{return fmt.Sprintf("isolated process exit %d",int(e))}
func (e remoteExit) ExitCode()int{return int(e)}
// DialIsolated verifies the actual root server peer, not just its pathname.
// Call only after normal core authorization and fixed native profile selection.
func DialIsolated(ctx context.Context,socket string,request BrokerRequest)(ProcessPTY,error){
    conn,err:=connectBroker(ctx,socket);if err!=nil{return nil,err}
    fail:=func()(ProcessPTY,error){conn.Close();return nil,ErrIsolation}
    data,err:=json.Marshal(request);if err!=nil||len(data)>65536{return fail()}
    deadline:=time.Now().Add(10*time.Second);if limit,ok:=ctx.Deadline();ok&&limit.Before(deadline){deadline=limit};conn.SetDeadline(deadline)
    if binary.Write(conn,binary.BigEndian,uint32(len(data)))!=nil{return fail()}
    for len(data)>0{n,err:=conn.Write(data);if err!=nil||n==0{return fail()};data=data[n:]}
    marker:=make([]byte,1);rights:=make([]byte,syscall.CmsgSpace(4))
    n,oobn,flags,_,err:=conn.ReadMsgUnix(marker,rights)
    messages,parseErr:=syscall.ParseSocketControlMessage(rights[:oobn]);fds:=[]int{}
    for _,message:=range messages{received,e:=syscall.ParseUnixRights(&message);if e!=nil{parseErr=e};fds=append(fds,received...)}
    if err!=nil||parseErr!=nil||n!=1||marker[0]!=1||flags&syscall.MSG_CTRUNC!=0||len(fds)!=1{for _,fd:=range fds{syscall.Close(fd)};return fail()}
    controlFD:=fds[0];syscall.CloseOnExec(controlFD)
    streamFD,err:=syscall.Dup(controlFD);if err!=nil{syscall.Close(controlFD);return fail()};syscall.CloseOnExec(streamFD)
    if syscall.SetNonblock(streamFD,true)!=nil{syscall.Close(streamFD);syscall.Close(controlFD);return fail()}
    p:=&RemotePTY{conn:conn,control:os.NewFile(uintptr(controlFD),"isolated-pty-control"),stream:os.NewFile(uintptr(streamFD),"isolated-pty-stream"),done:make(chan struct{})}
    conn.SetDeadline(time.Time{})
    go func(){var code int32;err:=binary.Read(conn,binary.BigEndian,&code);if err!=nil{p.result=ErrIsolation;p.Close()}else if code!=0{p.result=remoteExit(code)};close(p.done)}()
    return p,nil
}
func (p *RemotePTY) Read(data []byte)(int,error){n,err:=p.stream.Read(data);if errors.Is(err,syscall.EIO){err=io.EOF};return n,err}
func (p *RemotePTY) Write(data []byte)(int,error){p.writeMu.Lock();defer p.writeMu.Unlock();if len(data)>262144{return 0,ErrPlan};if err:=p.stream.SetWriteDeadline(time.Now().Add(5*time.Second));err!=nil{return 0,err};return p.stream.Write(data)}
func (p *RemotePTY) Size()(int,int,error){p.mu.Lock();defer p.mu.Unlock();if p.closed{return 0,0,ErrClosed};return isolatedSize(p.control)}
func (p *RemotePTY) Resize(cols,rows int)error{p.mu.Lock();defer p.mu.Unlock();if p.closed{return ErrClosed};return isolatedResize(p.control,cols,rows)}
func (p *RemotePTY) Wait()error{<-p.done;return p.result}
func (p *RemotePTY) Done()<-chan struct{}{return p.done}
func (p *RemotePTY) Close()error{p.mu.Lock();defer p.mu.Unlock();if p.closed{return nil};p.closed=true;p.conn.Close();p.control.Close();return p.stream.Close()}
func (p *RemotePTY) signal(command byte)error{p.mu.Lock();defer p.mu.Unlock();if p.closed{return ErrClosed};p.conn.SetWriteDeadline(time.Now().Add(5*time.Second));_,err:=p.conn.Write([]byte{command});return err}
func (p *RemotePTY) Stop()error{err:=p.signal('K');p.stream.Close();return err}
func (p *RemotePTY) Shutdown(ctx context.Context)error{
    if ctx==nil{return ErrPlan};select{case <-p.done:return p.Wait();default:}
    if err:=p.signal('T');err!=nil{return err}
    select{case <-p.done:return p.Wait();case <-ctx.Done():p.Stop();p.Close();<-p.done;return ctx.Err()}
}

// ListenBroker never unlinks an existing socket. Deployment must establish the
// root-owned parent and explicitly remove a stale endpoint after owner checks.
func ListenBroker(ctx context.Context,path string,policy *IsolatedPolicy)error{
    if ctx==nil||policy==nil||os.Geteuid()!=0||!filepath.IsAbs(path)||platform.RootPath(filepath.Dir(path),true)!=nil{return ErrIsolation}
    if _,err:=os.Lstat(path);!os.IsNotExist(err){return ErrIsolation}
    listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:path,Net:"unix"});if err!=nil{return ErrIsolation};defer listener.Close()
    if os.Chown(path,0,int(policy.controlGID))!=nil||os.Chmod(path,0660)!=nil{return ErrIsolation}
    var mu sync.Mutex;peers:=map[*net.UnixConn]bool{};var workers sync.WaitGroup
    done:=make(chan struct{})
    go func(){select{case <-ctx.Done():listener.Close();mu.Lock();for peer:=range peers{peer.Close()};mu.Unlock();case <-done:}}()
    defer func(){listener.Close();mu.Lock();for peer:=range peers{peer.Close()};mu.Unlock();workers.Wait();close(done)}()
    for{
        peer,err:=listener.AcceptUnix();if err!=nil{if ctx.Err()!=nil{return nil};return err}
        mu.Lock();if len(peers)>=32||ctx.Err()!=nil{mu.Unlock();peer.Close();continue};peers[peer]=true;workers.Add(1);mu.Unlock()
        go func(){defer workers.Done();ServeBrokerConnection(peer,policy);mu.Lock();delete(peers,peer);mu.Unlock()}()
    }
}

type executionSlots struct{mu sync.Mutex;active map[string]bool}

func(policy *executionSlots)reserveExecution(key string,limit int)(func(),error){
    policy.mu.Lock();defer policy.mu.Unlock()
    if policy.active==nil{policy.active=map[string]bool{}}
    if policy.active[key]||len(policy.active)>=limit{return nil,ErrIsolation}
    policy.active[key]=true
    var released sync.Once
    return func(){released.Do(func(){policy.mu.Lock();delete(policy.active,key);policy.mu.Unlock()})},nil
}
