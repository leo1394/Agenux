package deployment

import (
    "context"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "errors"
    "os"
    "os/exec"
    "os/user"
    "path/filepath"
    "runtime"
    "strconv"
    "syscall"
    "time"
)

// SocketAccess accepts only a protected root-owned parent, so an execution or
// control user cannot replace the endpoint with a symlink between ACL commands.
// Legacy service-user-writable public directories are deliberately not accepted.
type SocketAccess struct{path string;owner uint32;device,inode uint64}
func OpenSocketAccess(path string,owner uint32)(*SocketAccess,error){
    if os.Geteuid()!=0||!filepath.IsAbs(path)||filepath.Clean(path)!=path||execution.ValidateAdministratorPath(filepath.Dir(path),true)!=nil{return nil,errors.New("unsafe public socket directory")}
    info,err:=os.Lstat(path);if err!=nil{return nil,err};stat,ok:=info.Sys().(*syscall.Stat_t)
    if !ok||info.Mode()&os.ModeType!=os.ModeSocket||stat.Uid!=owner{return nil,errors.New("unsafe public socket")}
    return &SocketAccess{path,owner,uint64(stat.Dev),uint64(stat.Ino)},nil
}
func(s *SocketAccess)check()error{
    if os.Geteuid()!=0{return errors.New("socket ACL changes require root")}
    info,err:=os.Lstat(s.path);if err!=nil{return err};stat,ok:=info.Sys().(*syscall.Stat_t)
    if !ok||info.Mode()&os.ModeType!=os.ModeSocket||stat.Uid!=s.owner||uint64(stat.Dev)!=s.device||uint64(stat.Ino)!=s.inode{return errors.New("public socket identity changed")};return nil
}
func(s *SocketAccess)command(parent context.Context,name string,args ...string)error{
    if err:=s.check();err!=nil{return err}
    ctx,cancel:=context.WithTimeout(parent,3*time.Second);defer cancel()
    command:=exec.CommandContext(ctx,name,args...);command.Env=[]string{"PATH=/usr/bin:/bin","LC_ALL=C"};command.WaitDelay=time.Second
    if err:=command.Run();err!=nil{return errors.New("socket ACL operation failed")};return s.check()
}
func(s *SocketAccess)Deny(ctx context.Context)error{
    if err:=s.check();err!=nil{return err}
    modeErr:=os.Chmod(s.path,0600)
    var aclErr error
    if runtime.GOOS=="darwin"{aclErr=s.command(ctx,"/bin/chmod","-N",s.path)}else if runtime.GOOS=="linux"{aclErr=s.command(ctx,"/usr/bin/setfacl","-b",s.path)}else{aclErr=errors.New("unsupported ACL platform")}
    return errors.Join(modeErr,aclErr,s.check())
}
func(s *SocketAccess)Allow(ctx context.Context,accounts []Account)error{
    if len(accounts)>128{return errors.New("socket allowlist too large")}
    for _,account:=range accounts{
        current,err:=user.LookupId(strconv.FormatUint(uint64(account.UID),10))
        if err!=nil||account.UID==0||!accountName.MatchString(account.Name)||current.Username!=account.Name||!identity.SystemAccess(identity.Principal{UID:account.UID,Username:account.Name}){return errors.New("account no longer eligible")}
    }
    if err:=s.Deny(ctx);err!=nil{return err}
    for _,account:=range accounts{
        var err error
        if runtime.GOOS=="darwin"{err=s.command(ctx,"/bin/chmod","+a","user:"+account.Name+" allow read,write",s.path)}else{err=s.command(ctx,"/usr/bin/setfacl","-m","u:"+strconv.FormatUint(uint64(account.UID),10)+":rw",s.path)}
        if err!=nil{cleanup,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel();return errors.Join(err,s.Deny(cleanup))}
    };return nil
}
