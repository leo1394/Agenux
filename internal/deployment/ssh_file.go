package deployment

import (
    "bytes"
    "context"
    "time"
    "agenux-cli/internal/execution"
    "encoding/json"
    "errors"
    "io"
    "os"
    "path/filepath"
    "syscall"
)

// SSHFile holds the installer lock for the complete validate/write/reload cycle.
// Its parent directory must be administrator-owned and protected before opening.
type SSHFile struct{path string;owner uint32;lock *os.File}
type sshJournal struct{Version int;Old,Next []byte;Mode uint32;UID,GID uint32}
func OpenSSHFile(path string)(*SSHFile,error){
    if os.Geteuid()!=0{return nil,errors.New("SSH installation requires root")}
    if execution.ValidateAdministratorPath(filepath.Dir(path),true)!=nil||execution.ValidateAdministratorPath(path,false)!=nil{return nil,errors.New("unsafe administrator SSH path")}
    return openSSHFile(path,0)
}
func openSSHFile(path string,owner uint32)(*SSHFile,error){
    if !filepath.IsAbs(path)||filepath.Clean(path)!=path{return nil,errors.New("invalid SSH path")}
    parent,err:=os.Lstat(filepath.Dir(path));if err!=nil{return nil,err}
    stat,ok:=parent.Sys().(*syscall.Stat_t)
    if !ok||!parent.IsDir()||stat.Uid!=owner||parent.Mode().Perm()&0022!=0{return nil,errors.New("unsafe SSH directory")}
    fd,err:=syscall.Open(path+".agenux-lock",syscall.O_RDWR|syscall.O_CREAT|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0600);if err!=nil{return nil,err}
    lock:=os.NewFile(uintptr(fd),"SSH installer lock");st,err:=lock.Stat()
    if err!=nil{lock.Close();return nil,err};info:=st.Sys().(*syscall.Stat_t)
    if !st.Mode().IsRegular()||info.Uid!=owner||info.Nlink!=1||st.Mode().Perm()!=0600||st.Size()!=0{lock.Close();return nil,errors.New("unsafe SSH lock")}
    if err=syscall.Flock(fd,syscall.LOCK_EX|syscall.LOCK_NB);err!=nil{lock.Close();return nil,errors.New("SSH installation already in progress")}
    result:=&SSHFile{path,owner,lock};if _,_,err=result.readFile(path,1048576,false);err!=nil{lock.Close();return nil,err};return result,nil
}
func(s *SSHFile)Close()error{if s.lock==nil{return nil};err:=s.lock.Close();s.lock=nil;return err}
func(s *SSHFile)readFile(path string,limit int64,private bool)([]byte,os.FileInfo,error){
    if s.lock==nil{return nil,nil,errors.New("SSH transaction closed")}
    fd,err:=syscall.Open(path,syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0);if err!=nil{return nil,nil,err}
    file:=os.NewFile(uintptr(fd),path);defer file.Close();st,err:=file.Stat();if err!=nil{return nil,nil,err};info:=st.Sys().(*syscall.Stat_t)
    if !st.Mode().IsRegular()||info.Uid!=s.owner||info.Nlink!=1||st.Size()>limit||st.Mode().Perm()&0022!=0||private&&st.Mode().Perm()!=0600{return nil,nil,errors.New("unsafe SSH file")}
    data,err:=io.ReadAll(io.LimitReader(file,limit+1));if int64(len(data))>limit{return nil,nil,errors.New("SSH file too large")};return data,st,err
}
func(s *SSHFile)Read()([]byte,error){data,_,err:=s.readFile(s.path,1048576,false);return data,err}
func(s *SSHFile)syncDirectory()error{file,err:=os.Open(filepath.Dir(s.path));if err!=nil{return err};defer file.Close();return file.Sync()}
func(s *SSHFile)replace(path string,data []byte,mode os.FileMode,uid,gid uint32)error{
    if s.lock==nil{return errors.New("SSH transaction closed")}
    file,err:=os.CreateTemp(filepath.Dir(s.path),".agenux-ssh-");if err!=nil{return err};defer os.Remove(file.Name())
    if err=file.Chmod(mode);err==nil&&os.Geteuid()==0{err=file.Chown(int(uid),int(gid))}
    if err==nil{_,err=file.Write(data)};if err==nil{err=file.Sync()};closeErr:=file.Close();if err==nil{err=closeErr};if err!=nil{return err}
    if err=os.Rename(file.Name(),path);err!=nil{return err};return s.syncDirectory()
}
func(s *SSHFile)CompareReplace(expected,next []byte)error{
    if len(next)>1048576{return errors.New("SSH candidate too large")}
    actual,st,err:=s.readFile(s.path,1048576,false);if err!=nil{return err};if !bytes.Equal(actual,expected){return errors.New("SSH configuration changed concurrently")}
    info:=st.Sys().(*syscall.Stat_t);return s.replace(s.path,next,st.Mode().Perm(),info.Uid,info.Gid)
}
// Prepare must be called before committing. A journal is never overwritten;
// interruption requires explicit recovery, not a fresh installation attempt.
func(s *SSHFile)Prepare(next []byte)error{
    if len(next)>1048576{return errors.New("SSH candidate too large")}
    if _,err:=os.Lstat(s.path+".agenux-journal");!os.IsNotExist(err){return errors.New("SSH recovery required")}
    old,st,err:=s.readFile(s.path,1048576,false);if err!=nil{return err};info:=st.Sys().(*syscall.Stat_t)
    data,err:=json.Marshal(sshJournal{1,old,next,uint32(st.Mode().Perm()),info.Uid,info.Gid});if err!=nil{return err}
    return s.replace(s.path+".agenux-journal",data,0600,s.owner,info.Gid)
}
func(s *SSHFile)Journal()(old,next []byte,err error){
    data,_,err:=s.readFile(s.path+".agenux-journal",3000000,true);if err!=nil{return nil,nil,err}
    var entry sshJournal;decoder:=json.NewDecoder(bytes.NewReader(data));decoder.DisallowUnknownFields()
    if decoder.Decode(&entry)!=nil||decoder.Decode(new(any))!=io.EOF||entry.Version!=1||entry.UID!=s.owner||len(entry.Old)>1048576||len(entry.Next)>1048576{return nil,nil,errors.New("invalid SSH recovery journal")}
    return entry.Old,entry.Next,nil
}
func(s *SSHFile)Finish(expected []byte)error{
    actual,err:=s.Read();if err!=nil{return err};if !bytes.Equal(actual,expected){return errors.New("SSH configuration changed before completion")}
    if err=os.Remove(s.path+".agenux-journal");err!=nil{return err};return s.syncDirectory()
}

// ApplyDurable keeps the journal until both the on-disk configuration and the
// service reload are confirmed. Recovery is explicit after any uncertain error.
func(s *SSHFile)ApplyDurable(ctx context.Context,build func([]byte)([]byte,error),validate func(context.Context,[]byte)error,reload func(context.Context)error)error{
    if build==nil||validate==nil||reload==nil{return errors.New("invalid SSH installation callbacks")}
    if _,err:=os.Lstat(s.path+".agenux-journal");!os.IsNotExist(err){return errors.New("SSH recovery required")}
    old,err:=s.Read();if err!=nil{return err};next,err:=build(bytes.Clone(old));if err!=nil{return err}
    if err=validate(ctx,next);err!=nil{return err};if ctx.Err()!=nil{return ctx.Err()}
    if bytes.Equal(old,next){return nil}
    if err=s.Prepare(next);err!=nil{return err}
    if err=s.CompareReplace(old,next);err!=nil{return err}
    if err=reload(ctx);err!=nil{
        recovery,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
        return errors.Join(err,s.Recover(recovery,validate,reload))
    }
    return s.Finish(next)
}
func(s *SSHFile)Recover(ctx context.Context,validate func(context.Context,[]byte)error,reload func(context.Context)error)error{
    if validate==nil||reload==nil{return errors.New("invalid recovery callbacks")}
    old,next,err:=s.Journal();if err!=nil{return err}
    actual,err:=s.Read();if err!=nil{return err}
    if !bytes.Equal(actual,old)&&!bytes.Equal(actual,next){return errors.New("SSH recovery conflicts with administrator changes")}
    if err=validate(ctx,old);err!=nil{return err};if ctx.Err()!=nil{return ctx.Err()}
    if !bytes.Equal(actual,old){if err=s.CompareReplace(next,old);err!=nil{return err}}
    if err=reload(ctx);err!=nil{return err};return s.Finish(old)
}
