package execution

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "context"
    "encoding/binary"
    "encoding/json"
    "io"
    "net"
    "os"
    "path/filepath"
    "reflect"
    "syscall"
    "time"
)
func (p *IsolatedPolicy) createNative(ctx context.Context,request BrokerRequest)(string,error){
    if os.Geteuid()!=0||p==nil||!identity.ValidPrincipalID(request.Session)||request.Run!=nil{return "",ErrIsolation}
    profile,ok:=p.profiles[request.Principal];if !ok{return "",ErrIsolation};n:=profile.Native;plan:=request.Plan
    if plan.ProjectID!=""&&(!identity.ValidPrincipalID(plan.ProjectID)||validateProjectDirectory(profile,request.Principal,plan.ProjectID)!=nil){return "",ErrIsolation}
    if n.Type!="opencode"||plan.Principal!=request.Principal||plan.Session!=request.Session||len(plan.Args)!=0||plan.NativeID!=""||plan.Executable!=n.Executable||plan.Directory!=executionCWD(n.DataRoot,request.Principal,request.Session,plan.ProjectID)||!reflect.DeepEqual(plan.Environment,n.Environment){return "",ErrIsolation}
    if rootPath(n.Executable,false)!=nil||rootPath(n.DataRoot,true)!=nil||ownedHome(profile.Home,profile.UID)!=nil||prepareExecutionDirectory(profile,request.Principal,request.Session)!=nil{return "",ErrIsolation}
    entry,release,err:=p.acquireRuntime(n,"");if err!=nil{return "",err};defer release();plan.Executable=entry
    return createOpenCode(ctx,plan,&syscall.Credential{Uid:profile.UID,Gid:profile.GID,Groups:[]uint32{},NoSetGroups:false})
}
func serveCreate(conn *net.UnixConn,policy *IsolatedPolicy,request BrokerRequest,release func())error{
    ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel();conn.SetReadDeadline(time.Time{})
    closed:=make(chan struct{});go func(){defer close(closed);var extra [1]byte;conn.Read(extra[:]);cancel()}()
    defer func(){conn.Close();<-closed}()
    id,err:=policy.createNative(ctx,request);if err!=nil||!validOpenCodeID(id){id=""}
    release()
    data,_:=json.Marshal(struct{NativeID string `json:"nativeId"`}{id})
    conn.SetWriteDeadline(time.Now().Add(5*time.Second));if binary.Write(conn,binary.BigEndian,uint32(len(data)))!=nil{return ErrIsolation}
    if _,writeErr:=conn.Write(data);writeErr!=nil{return ErrIsolation};return err
}
// IsolatedOpenCodeCreator creates only through the configured root broker. The
// root process reconstructs and validates the plan before dropping credentials.
func IsolatedOpenCodeCreator(socket string)adapter.Creator{
    return func(ctx context.Context,plan adapter.Plan)(string,error){
        if ctx==nil||!identity.ValidPrincipalID(plan.Principal)||!identity.ValidPrincipalID(plan.Session){return "",ErrIsolation}
        conn,err:=connectBroker(ctx,socket);if err!=nil{return "",err};defer conn.Close()
        data,err:=json.Marshal(BrokerRequest{Version:1,Operation:"create",Principal:plan.Principal,Session:plan.Session,Plan:plan});if err!=nil||len(data)>65536{return "",ErrIsolation}
        deadline:=time.Now().Add(35*time.Second);if limit,ok:=ctx.Deadline();ok&&limit.Before(deadline){deadline=limit};conn.SetDeadline(deadline)
        done:=make(chan struct{});go func(){select{case <-ctx.Done():conn.Close();case <-done:}}();defer close(done)
        if binary.Write(conn,binary.BigEndian,uint32(len(data)))!=nil{return "",ErrIsolation}
        if _,err=conn.Write(data);err!=nil{return "",ErrIsolation}
        var length uint32;if binary.Read(conn,binary.BigEndian,&length)!=nil||length==0||length>1024{return "",ErrIsolation}
        reply:=make([]byte,length);if _,err=io.ReadFull(conn,reply);err!=nil{return "",ErrIsolation};var value struct{NativeID string `json:"nativeId"`}
        if json.Unmarshal(reply,&value)!=nil||!validOpenCodeID(value.NativeID){return "",ErrIsolation};return value.NativeID,nil
    }
}
func connectBroker(ctx context.Context,socket string)(*net.UnixConn,error){
    if ctx==nil||!filepath.IsAbs(socket)||rootPath(filepath.Dir(socket),true)!=nil{return nil,ErrIsolation}
    st,err:=os.Lstat(socket);if err!=nil{return nil,ErrIsolation};stat,ok:=st.Sys().(*syscall.Stat_t)
    if !ok||st.Mode()&os.ModeSocket==0||stat.Uid!=0||st.Mode().Perm()!=0660||!noExtendedACL(socket){return nil,ErrIsolation}
    raw,err:=(&net.Dialer{Timeout:5*time.Second}).DialContext(ctx,"unix",socket);if err!=nil{return nil,ErrIsolation};conn:=raw.(*net.UnixConn)
    uid,err:=peerUID(conn);if err!=nil||uid!=0{conn.Close();return nil,ErrIsolation};return conn,nil
}
