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
    "io"
    "net"
    "os"
    "os/exec"
    "path/filepath"
    "reflect"
    "strconv"
    "syscall"
    "time"
)
// RunHistoryWorker has no root mode. The broker selects the fixed directory,
// then drops UID/GID and all supplementary groups before this reader executes.
func RunHistoryWorker(directory,cursor string,output io.Writer)error{
    if os.Geteuid()==0||!filepath.IsAbs(directory)||filepath.Clean(directory)!=directory{return ErrIsolation}
    var before *int;if cursor!="last"{value,err:=strconv.Atoi(cursor);if err!=nil||value<0{return adapter.ErrHistory};before=&value}
    fd,err:=syscall.Open(directory,syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY,0);if err!=nil{return ErrIsolation}
    dir:=os.NewFile(uintptr(fd),directory);defer dir.Close();st,err:=dir.Stat();if err!=nil{return ErrIsolation};owner,ok:=st.Sys().(*syscall.Stat_t)
    if !ok||owner.Uid!=uint32(os.Geteuid())||st.Mode().Perm()!=0700{return ErrIsolation}
    // chdir is confined to this one-shot worker, never the broker/core.
    if dir.Chdir()!=nil{return ErrIsolation}
    inputFD,err:=syscall.Open("pi.jsonl",syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0)
    if os.IsNotExist(err){page,e:=adapter.ReadPiHistory(bytes.NewReader(nil),before);if e!=nil{return e};return json.NewEncoder(output).Encode(page)}
    if err!=nil{return adapter.ErrHistory};input:=os.NewFile(uintptr(inputFD),"pi.jsonl");defer input.Close()
    info,err:=input.Stat();if err!=nil{return adapter.ErrHistory};stat,ok:=info.Sys().(*syscall.Stat_t)
    if !ok||!info.Mode().IsRegular()||stat.Nlink!=1||stat.Uid!=uint32(os.Geteuid())||info.Mode().Perm()&0022!=0{return adapter.ErrHistory}
    page,err:=adapter.ReadPiHistory(input,before);if err!=nil{return err};return json.NewEncoder(output).Encode(page)
}
func (p *IsolatedPolicy) nativeHistory(ctx context.Context,request BrokerRequest)(adapter.HistoryPage,error){
    empty:=adapter.HistoryPage{}
    if os.Geteuid()!=0||p==nil||!identity.ValidPrincipalID(request.Session)||!identity.ValidPrincipalID(request.Principal)||request.Run!=nil||request.Task!=nil||request.ProjectID!=""||request.Cols!=0||request.Rows!=0||!reflect.DeepEqual(request.Plan,adapter.Plan{})||request.Before!=nil&&*request.Before<0{return empty,ErrIsolation}
    profile,ok:=p.profiles[request.Principal];if !ok||!adapter.Lookup(profile.Native.Type).UsesBridge(){return empty,ErrIsolation}
    directory:=filepath.Join(profile.Native.DataRoot,request.Principal,request.Session)
    if platform.RootPath(profile.Native.DataRoot,true)!=nil{return empty,ErrIsolation}
    if _,err:=os.Lstat(filepath.Dir(directory));os.IsNotExist(err){return adapter.ReadPiHistory(bytes.NewReader(nil),request.Before)}
    if platform.RootPath(filepath.Dir(directory),true)!=nil{return empty,ErrIsolation}
    st,err:=os.Lstat(directory);if os.IsNotExist(err){return adapter.ReadPiHistory(bytes.NewReader(nil),request.Before)};if err!=nil{return empty,ErrIsolation};owner,ok:=st.Sys().(*syscall.Stat_t)
    if !ok||!st.IsDir()||st.Mode().Perm()!=0700||owner.Uid!=profile.UID||owner.Gid!=profile.GID||!platform.NoExtendedACL(directory){return empty,ErrIsolation}
    executable,err:=os.Executable();if err!=nil||platform.RootPath(executable,false)!=nil{return empty,ErrIsolation}
    cursor:="last";if request.Before!=nil{cursor=strconv.Itoa(*request.Before)}
    childCtx,cancel:=context.WithTimeout(ctx,10*time.Second);defer cancel();output:=&taskOutput{limit:3100000,cancel:cancel}
    command:=exec.CommandContext(childCtx,executable,"--native-history",directory,cursor);command.Dir=directory;command.Env=[]string{"PATH=/usr/bin:/bin","LANG=C"};command.WaitDelay=time.Second
    command.SysProcAttr=&syscall.SysProcAttr{Credential:profile.credential()}
    command.Stdout=taskWriter{output,true};command.Stderr=taskWriter{output,false}
    if command.Run()!=nil{return empty,ErrIsolation};output.mu.Lock();defer output.mu.Unlock()
    var page adapter.HistoryPage;if output.overflow||json.Unmarshal(output.stdout.Bytes(),&page)!=nil{return empty,ErrIsolation};return page,nil
}
func serveHistory(conn *net.UnixConn,policy *IsolatedPolicy,request BrokerRequest)error{
    ctx,cancel:=context.WithTimeout(context.Background(),12*time.Second);defer cancel();conn.SetReadDeadline(time.Time{})
    done:=make(chan struct{});go func(){defer close(done);var extra [1]byte;conn.Read(extra[:]);cancel()}();defer func(){conn.Close();<-done}()
    page,err:=policy.nativeHistory(ctx,request);if err!=nil{return err};data,err:=json.Marshal(page);if err!=nil||len(data)>3100000{return ErrIsolation}
    conn.SetWriteDeadline(time.Now().Add(5*time.Second));if binary.Write(conn,binary.BigEndian,uint32(len(data)))!=nil{return ErrIsolation};_,err=io.Copy(conn,bytes.NewReader(data));return err
}
func ReadIsolatedHistory(ctx context.Context,socket,principal,sid string,before *int)(adapter.HistoryPage,error){
    empty:=adapter.HistoryPage{};if !identity.ValidPrincipalID(principal)||!identity.ValidPrincipalID(sid)||before!=nil&&*before<0{return empty,adapter.ErrHistory}
    conn,err:=connectBroker(ctx,socket);if err!=nil{return empty,err};defer conn.Close();conn.SetDeadline(time.Now().Add(20*time.Second))
    done:=make(chan struct{});defer close(done);go func(){select{case <-ctx.Done():conn.Close();case <-done:}}()
    if writeTaskFrame(conn,BrokerRequest{Delegation:nativeRoute(ctx),Version:1,Operation:"history",Principal:principal,Session:sid,Before:before})!=nil{return empty,ErrIsolation}
    var size uint32;if binary.Read(conn,binary.BigEndian,&size)!=nil||size==0||size>3100000{return empty,ErrIsolation}
    data:=make([]byte,size);if _,err=io.ReadFull(conn,data);err!=nil{return empty,ErrIsolation}
    var page adapter.HistoryPage;if json.Unmarshal(data,&page)!=nil||page.Messages==nil||len(page.Messages)>40{return empty,ErrIsolation};return page,nil
}
