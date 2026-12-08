// Package store owns the candidate core's private, single-writer state directory.
// It deliberately refuses the legacy runtime's state; this is not a migration tool.
package store

import (
    "errors"
    "io"
    "os"
    "path/filepath"
    "strings"
    "sync"
    "syscall"
)

var ErrUnsafe = errors.New("unsafe candidate state")
var ErrLocked = errors.New("candidate state already in use")
var ErrClosed = errors.New("candidate state closed")

type Store struct {
    home string
    lock *os.File
    mu sync.Mutex
}

func OpenCandidate(home string)(*Store,error){
    st,err:=os.Lstat(home);if err!=nil{return nil,err}
    stat,ok:=st.Sys().(*syscall.Stat_t)
    if !ok||!st.IsDir()||st.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky)!=0||st.Mode().Perm()!=0700||stat.Uid!=uint32(os.Getuid()){return nil,ErrUnsafe}
    // Legacy SQLite locking and flock are not interoperable. Never claim that
    // this lock excludes a JS core on the same production directory.
    for _,name:=range []string{"service-lock.sqlite","scheduler.sqlite","workspace-migration.json"}{
        if _,err:=os.Lstat(filepath.Join(home,name));err==nil{return nil,ErrUnsafe}else if !os.IsNotExist(err){return nil,err}
    }
    fd,err:=syscall.Open(filepath.Join(home,"go-core.lock"),syscall.O_RDWR|syscall.O_CREAT|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0600)
    if err!=nil{return nil,ErrUnsafe}
    file:=os.NewFile(uintptr(fd),"go-core.lock")
    if err=privateFile(file,0600,0);err!=nil{file.Close();return nil,err}
    if err=syscall.Flock(fd,syscall.LOCK_EX|syscall.LOCK_NB);err!=nil{file.Close();return nil,ErrLocked}
    s:=&Store{home:home,lock:file}
    err=s.Update(func(tx *Tx)error{
        data,err:=tx.Read("go-core.version",16,0600)
        if os.IsNotExist(err){return tx.Write("go-core.version",[]byte("1\n"))}
        if err!=nil{return err}
        if string(data)!="1\n"{return ErrUnsafe};return nil
    })
    if err!=nil{s.Close();return nil,err}
    return s,nil
}

func privateFile(file *os.File,mode os.FileMode,max int64)error{
    st,err:=file.Stat();if err!=nil{return err}
    stat,ok:=st.Sys().(*syscall.Stat_t)
    if !ok||!st.Mode().IsRegular()||st.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky)!=0||stat.Uid!=uint32(os.Getuid())||stat.Nlink!=1||(st.Mode().Perm()!=mode&&!(mode==0400&&st.Mode().Perm()==0600))||st.Size()>max{return ErrUnsafe}
    if mode==0400&&st.Mode().Perm()==0600{return file.Chmod(0400)}
    return nil
}

// Update excludes Close and other in-process operations. Tx is valid only
// during the callback, which must not recursively call Store methods.
func (s *Store) Update(fn func(*Tx)error)error{
    s.mu.Lock();defer s.mu.Unlock()
    if s.lock==nil{return ErrClosed}
    tx:=&Tx{home:s.home,active:true}
    defer func(){tx.mu.Lock();tx.active=false;tx.mu.Unlock()}()
    return fn(tx)
}
func (s *Store) Close()error{
    s.mu.Lock();defer s.mu.Unlock()
    if s.lock==nil{return nil}
    err:=s.lock.Close();s.lock=nil;return err
}

type Tx struct{home string;mu sync.Mutex;active bool}
func validName(name string)bool{return name!=""&&name!="."&&name!=".."&&!strings.ContainsAny(name,"/\\\x00")&&name!="go-core.lock"}

func (tx *Tx) Read(name string,max int64,mode os.FileMode)([]byte,error){
    tx.mu.Lock();defer tx.mu.Unlock()
    if !tx.active{return nil,ErrClosed}
    if !validName(name)||max<0||max>1048576{return nil,ErrUnsafe}
    fd,err:=syscall.Open(filepath.Join(tx.home,name),syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0)
    if err!=nil{if err==syscall.ENOENT{return nil,os.ErrNotExist};return nil,ErrUnsafe}
    file:=os.NewFile(uintptr(fd),name);defer file.Close()
    if err:=privateFile(file,mode,max);err!=nil{return nil,err}
    data,err:=io.ReadAll(io.LimitReader(file,max+1));if int64(len(data))>max{return nil,ErrUnsafe};return data,err
}

// Write atomically replaces one file. It is not a multi-file transaction.
// A sync error is returned even if rename already committed; callers must fail
// closed and reload disk state rather than authorizing on an uncertain write.
func (tx *Tx) Write(name string,data []byte)error{
    tx.mu.Lock();defer tx.mu.Unlock()
    if !tx.active{return ErrClosed}
    if !validName(name)||len(data)>1048576{return ErrUnsafe}
    target:=filepath.Join(tx.home,name)
    if st,err:=os.Lstat(target);err==nil{
        stat,ok:=st.Sys().(*syscall.Stat_t)
        if !ok||!st.Mode().IsRegular()||st.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky)!=0||stat.Uid!=uint32(os.Getuid())||stat.Nlink!=1||st.Mode().Perm()!=0600{return ErrUnsafe}
    }else if !os.IsNotExist(err){return err}
    file,err:=os.CreateTemp(tx.home,".go-state-");if err!=nil{return err}
    tmp:=file.Name();defer os.Remove(tmp)
    if _,err=file.Write(data);err!=nil{file.Close();return err}
    if err=file.Sync();err!=nil{file.Close();return err}
    if err=file.Close();err!=nil{return err}
    if err=os.Rename(tmp,target);err!=nil{return err}
    dir,err:=os.Open(tx.home);if err!=nil{return err};defer dir.Close()
    return dir.Sync()
}
