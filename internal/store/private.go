package store

import (
    "encoding/json"
    "io"
    "os"
    "path/filepath"
    "syscall"
)

// Callers hold their domain's writer lock. Never follow a leaf symlink or
// trust a path-based ownership check before opening a state file.
func readPrivate(path string,max int64,mode os.FileMode)([]byte,error){
    fd,err:=syscall.Open(path,syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0)
    if err!=nil{if err==syscall.ENOENT{return nil,os.ErrNotExist};return nil,ErrUnsafe}
    file:=os.NewFile(uintptr(fd),path);defer file.Close()
    if err:=privateFile(file,mode,max);err!=nil{return nil,err}
    data,err:=io.ReadAll(io.LimitReader(file,max+1));if int64(len(data))>max{return nil,ErrUnsafe};return data,err
}

func ReadJSON(path string,max int64,dst any)error{
    if max<=0||max>512<<20{return ErrUnsafe}
    raw,err:=readPrivate(path,max,0600);if err!=nil{return err}
    return json.Unmarshal(raw,dst)
}

func SaveJSON(path string,value any)error{
    return replace(path,func(f *os.File)error{return json.NewEncoder(f).Encode(value)})
}

func replace(path string,write func(*os.File)error)error{
    if !filepath.IsAbs(path)||filepath.Clean(path)!=path||!validName(filepath.Base(path)){return ErrUnsafe}
    if st,err:=os.Lstat(path);err==nil{
        stat,ok:=st.Sys().(*syscall.Stat_t)
        if !ok||!st.Mode().IsRegular()||st.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky)!=0||stat.Uid!=uint32(os.Getuid())||stat.Nlink!=1||st.Mode().Perm()!=0600{return ErrUnsafe}
    }else if !os.IsNotExist(err){return err}
    dir:=filepath.Dir(path)
    f,err:=os.CreateTemp(dir,".go-state-");if err!=nil{return err}
    tmp:=f.Name();defer os.Remove(tmp)
    err=write(f)
    if err==nil{err=f.Sync()}
    if closeErr:=f.Close();err==nil{err=closeErr}
    if err!=nil{return err}
    if err=os.Rename(tmp,path);err!=nil{return err}
    return SyncDir(dir)
}

func SyncDir(path string)error{
    d,err:=os.Open(path);if err!=nil{return err}
    defer d.Close()
    return d.Sync()
}

func LockPrivateDir(root string)(*os.File,error){
    if !filepath.IsAbs(root)||filepath.Clean(root)!=root||root=="/"{return nil,ErrUnsafe}
    if err:=os.MkdirAll(root,0700);err!=nil{return nil,err}
    fd,err:=syscall.Open(root,syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW,0)
    if err!=nil{return nil,err}
    lock:=os.NewFile(uintptr(fd),root)
    st,err:=lock.Stat()
    if err!=nil||st.Mode().Perm()&0077!=0||st.Sys().(*syscall.Stat_t).Uid!=uint32(os.Getuid()){lock.Close();return nil,ErrUnsafe}
    if err=syscall.Flock(fd,syscall.LOCK_EX|syscall.LOCK_NB);err!=nil{lock.Close();return nil,err}
    return lock,nil
}
