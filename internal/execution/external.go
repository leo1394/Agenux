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
    "io"
    "net"
    "os"
    "os/exec"
    "path/filepath"
    "reflect"
    "syscall"
    "time"
)
type ExternalRequest struct{TargetID,BindingID string}
func externalCredentials(path string)(string,string,error){
    if platform.RootPath(path,false)!=nil{return "","",adapter.ErrExternalConfig};fd,err:=syscall.Open(path,syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0);if err!=nil{return "","",adapter.ErrExternalConfig};f:=os.NewFile(uintptr(fd),"external credential");defer f.Close();st,err:=f.Stat()
    if err!=nil||st.Mode().Perm()!=0600||st.Sys().(*syscall.Stat_t).Nlink!=1||st.Size()>65536{return "","",adapter.ErrExternalConfig};raw,err:=io.ReadAll(io.LimitReader(f,65537));if err!=nil||len(raw)>65536{return "","",adapter.ErrExternalConfig};var value struct{Username,Password string};decoder:=json.NewDecoder(bytes.NewReader(raw));decoder.DisallowUnknownFields();if decoder.Decode(&value)!=nil||decoder.Decode(new(any))!=io.EOF{return "","",adapter.ErrExternalConfig};return value.Username,value.Password,nil
}
func(p *IsolatedPolicy)externalTarget(ctx context.Context,request BrokerRequest)(IsolatedProfile,adapter.ExternalTarget,string,string,error){
    var target adapter.ExternalTarget;profile,ok:=p.profiles[request.Principal]
    if !ok||request.External==nil||request.Run!=nil||request.Task!=nil||request.Before!=nil||request.ProjectID!=""||!reflect.DeepEqual(request.Plan,adapter.Plan{}){return profile,target,"","",ErrIsolation}
    found:=false;for _,item:=range profile.External{if item.ID==request.External.TargetID&&item.Principal==request.Principal{target=item;found=true;break}}
    if !found{return profile,target,"","",adapter.ErrExternalIdentity};hash,err:=adapter.ExternalFingerprint(target);if err!=nil||hash!=request.External.BindingID{return profile,target,"","",adapter.ErrExternalIdentity}
    if target.Executable!=profile.Native.Executable||platform.RootPath(target.Executable,false)!=nil{return profile,target,"","",ErrIsolation}
    username,password,err:=externalCredentials(target.CredentialFile);if err==nil{err=adapter.ProbeExternal(ctx,target,hash,username,password)};return profile,target,username,password,err
}
func(p *IsolatedPolicy)startExternal(request BrokerRequest)(*LocalPTY,error){
    if !identity.ValidPrincipalID(request.Session)||request.Cols<1||request.Cols>4096||request.Rows<1||request.Rows>4096{return nil,ErrIsolation}
    ctx,cancel:=context.WithTimeout(context.Background(),15*time.Second);defer cancel();profile,target,username,password,err:=p.externalTarget(ctx,request);if err!=nil{return nil,err}
    if profile.validateHome()!=nil||prepareExecutionDirectory(profile,request.Principal,request.Session)!=nil{return nil,ErrIsolation}
    entry,release,err:=p.acquireRuntime(profile.Native,"");if err!=nil{return nil,err}
    command:=exec.Command(entry,"attach",target.Endpoint,"--session",target.NativeID,"--dir",target.Directory);command.Dir=filepath.Join(profile.Native.DataRoot,request.Principal,request.Session);command.Env=append(append([]string{},profile.Native.Environment...),"OPENCODE_SERVER_USERNAME="+username,"OPENCODE_SERVER_PASSWORD="+password)
    child,err:=startPTY(command,request.Cols,request.Rows,profile.credential())
    if err!=nil{release();return nil,err};go func(){child.Wait();release()}();return child,nil
}
func externalError(err error)error{for _,known:=range []error{adapter.ErrExternalConfig,adapter.ErrExternalIdentity,adapter.ErrExternalAuth,adapter.ErrExternalUnavailable,adapter.ErrExternalUnsupported}{if errors.Is(err,known)||err!=nil&&err.Error()==known.Error(){return known}};return ErrIsolation}
func serveExternalProbe(conn *net.UnixConn,policy *IsolatedPolicy,request BrokerRequest)error{
    if request.Session!=""||request.Cols!=0||request.Rows!=0{return ErrIsolation}
    ctx,cancel:=context.WithTimeout(context.Background(),15*time.Second);defer cancel();conn.SetReadDeadline(time.Time{});done:=make(chan struct{});go func(){defer close(done);var extra [1]byte;conn.Read(extra[:]);cancel()}();defer func(){conn.Close();<-done}()
    _,_,_,_,err:=policy.externalTarget(ctx,request);code:="";if err!=nil{code=externalError(err).Error()};raw,_:=json.Marshal(struct{Error string `json:"error"`}{code});conn.SetWriteDeadline(time.Now().Add(3*time.Second));if binary.Write(conn,binary.BigEndian,uint32(len(raw)))!=nil{return ErrIsolation};_,writeErr:=conn.Write(raw);return writeErr
}
func IsolatedExternalProbe(socket string)adapter.ExternalProbe{return func(ctx context.Context,principal,target,binding string)error{
    conn,err:=connectBroker(ctx,socket);if err!=nil{return err};defer conn.Close();deadline:=time.Now().Add(18*time.Second);if limit,ok:=ctx.Deadline();ok&&limit.Before(deadline){deadline=limit};conn.SetDeadline(deadline)
    done:=make(chan struct{});go func(){select{case <-ctx.Done():conn.Close();case <-done:}}();defer close(done)
    raw,_:=json.Marshal(BrokerRequest{Delegation:nativeRoute(ctx),Version:1,Operation:"external-probe",Principal:principal,External:&ExternalRequest{target,binding}});if binary.Write(conn,binary.BigEndian,uint32(len(raw)))!=nil{return ErrIsolation};if _,err=conn.Write(raw);err!=nil{return ErrIsolation};var length uint32;if binary.Read(conn,binary.BigEndian,&length)!=nil||length>1024||length==0{return ErrIsolation};raw=make([]byte,length);if _,err=io.ReadFull(conn,raw);err!=nil{return ErrIsolation};var response struct{Error string};if json.Unmarshal(raw,&response)!=nil{return ErrIsolation};if response.Error==""{return nil};return externalError(errors.New(response.Error))
}}
func StartIsolatedExternal(ctx context.Context,socket string,owner identity.Principal,sid string,binding adapter.ExternalBinding,cols,rows int,catalog string)(*Managed,error){
    child,err:=DialIsolated(ctx,socket,BrokerRequest{Delegation:nativeRoute(ctx),Version:1,Operation:"external",Principal:owner.ID,Session:sid,External:&ExternalRequest{binding.TargetID,binding.BindingID},Cols:cols,Rows:rows});if err!=nil{return nil,err};job,err:=Manage(child,catalog);if err!=nil{child.Stop();child.Wait();child.Close()};return job,err
}
