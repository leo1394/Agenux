package execution

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "context"
    "encoding/binary"
    "encoding/json"
    "net"
    "os"
    "path/filepath"
    "reflect"
    "syscall"
    "time"
)

func executionCWD(root,principal,sid,project string)string{if project!=""{return filepath.Join(root,principal,"projects",project)};return filepath.Join(root,principal,sid)}
func validateProjectDirectory(profile IsolatedProfile,principal,project string)error{
    if !identity.ValidPrincipalID(principal)||!identity.ValidPrincipalID(project){return ErrIsolation}
    path:=executionCWD(profile.Native.DataRoot,principal,"",project)
    if rootPath(filepath.Dir(path),true)!=nil{return ErrIsolation}
    st,err:=os.Lstat(path);if err!=nil{return ErrIsolation};stat,ok:=st.Sys().(*syscall.Stat_t)
    if !ok||!st.IsDir()||stat.Uid!=profile.UID||stat.Gid!=profile.GID||st.Mode().Perm()!=0700||!noExtendedACL(path){return ErrIsolation};return nil
}
func (p *IsolatedPolicy) provisionProject(principal,project string)error{
    if os.Geteuid()!=0||p==nil||!identity.ValidPrincipalID(principal)||!identity.ValidPrincipalID(project){return ErrIsolation}
    profile,ok:=p.profiles[principal];if !ok||rootPath(profile.Native.DataRoot,true)!=nil{return ErrIsolation}
    // Parents stay root-owned so the execution identity cannot replace a
    // project with a symlink or rename another project's directory.
    for _,parent:=range []string{filepath.Join(profile.Native.DataRoot,principal),filepath.Join(profile.Native.DataRoot,principal,"projects")}{if createTraversableParent(parent)!=nil||rootPath(parent,true)!=nil{return ErrIsolation}}
    path:=executionCWD(profile.Native.DataRoot,principal,"",project)
    if err:=os.Mkdir(path,0700);err==nil{if os.Chown(path,int(profile.UID),int(profile.GID))!=nil||os.Chmod(path,0700)!=nil{return ErrIsolation}}else if !os.IsExist(err){return ErrIsolation}
    return validateProjectDirectory(profile,principal,project)
}
func serveProject(conn *net.UnixConn,policy *IsolatedPolicy,r BrokerRequest)error{
    if r.Session!=""||r.Run!=nil||r.Task!=nil||r.Cols!=0||r.Rows!=0||!reflect.DeepEqual(r.Plan,adapter.Plan{}){return ErrIsolation}
    policy.mu.Lock();err:=policy.provisionProject(r.Principal,r.ProjectID);policy.mu.Unlock()
    marker:=byte(0);if err==nil{marker=1};conn.SetWriteDeadline(time.Now().Add(5*time.Second));if _,e:=conn.Write([]byte{marker});e!=nil{return e};return err
}
// This fixed operation accepts IDs, never a client-supplied path or UID.
func ProvisionProject(ctx context.Context,socket,principal,project string)error{
    if !identity.ValidPrincipalID(principal)||!identity.ValidPrincipalID(project){return ErrIsolation}
    conn,err:=connectBroker(ctx,socket);if err!=nil{return err};defer conn.Close()
    deadline:=time.Now().Add(10*time.Second);if limit,ok:=ctx.Deadline();ok&&limit.Before(deadline){deadline=limit};conn.SetDeadline(deadline)
    data,_:=json.Marshal(BrokerRequest{Version:1,Operation:"project",Principal:principal,ProjectID:project})
    if binary.Write(conn,binary.BigEndian,uint32(len(data)))!=nil{return ErrIsolation};if _,err=conn.Write(data);err!=nil{return ErrIsolation}
    var marker [1]byte;if _,err=conn.Read(marker[:]);err!=nil||marker[0]!=1{return ErrIsolation};return nil
}

func nativePlanArguments(n adapter.Profile,principal,sid string,plan adapter.Plan)([]string,error){
    if !identity.ValidPrincipalID(principal)||!identity.ValidPrincipalID(sid)||plan.ProjectID!=""&&!identity.ValidPrincipalID(plan.ProjectID){return nil,ErrIsolation}
    if plan.Principal!=principal||plan.Session!=sid||plan.Directory!=executionCWD(n.DataRoot,principal,sid,plan.ProjectID)||plan.Executable!=n.Executable||!reflect.DeepEqual(plan.Environment,n.Environment){return nil,ErrIsolation}
    expected:=[]string{"--session",plan.NativeID}
    if n.Type=="pi"{if plan.NativeID!="pi.jsonl"{return nil,ErrIsolation};expected=[]string{n.PiEntry,"-e",n.Bridge,"--session",filepath.Join(n.DataRoot,principal,sid,"pi.jsonl")};expected=append(expected,adapter.InstalledSkillArgs(n)...)}else if n.Type!="opencode"||!validOpenCodeID(plan.NativeID){return nil,ErrIsolation}
    if !reflect.DeepEqual(plan.Args,expected){return nil,ErrIsolation};return expected,nil
}
