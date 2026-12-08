package main

import (
    "bufio"
    "encoding/hex"
    "encoding/json"
    "errors"
    "io"
    "net"
    "os"
    "path/filepath"
    "strconv"
    "strings"
    "syscall"
    "time"
)

var errMFAAdmin=errors.New("MFA state operation failed; service must remain stopped")
type mfaStateRequest struct{Operation string;Key string;Counter int64}
type mfaStateReply struct{OK bool;Registered bool;Safe bool}
type mfaStateWorker struct{home string;lock *os.File;previous []byte;previousCounter int64;changed bool;replace func(string,[]byte,os.FileMode)error}
func openMFAState(home string)(*mfaStateWorker,error){
    if os.Geteuid()==0||!filepath.IsAbs(home)||filepath.Clean(home)!=home{return nil,errMFAAdmin}
    if err:=os.MkdirAll(home,0700);err!=nil{return nil,errMFAAdmin}
    st,err:=os.Lstat(home);if err!=nil||!st.IsDir()||st.Mode().Perm()!=0700||st.Sys().(*syscall.Stat_t).Uid!=uint32(os.Geteuid()){return nil,errMFAAdmin}
    file,err:=openMFAFile(filepath.Join(home,".mfa-admin.lock"),syscall.O_RDWR|syscall.O_CREAT,0600,0);if err!=nil{return nil,err}
    if err=syscall.Flock(int(file.Fd()),syscall.LOCK_EX|syscall.LOCK_NB);err!=nil{file.Close();return nil,errMFAAdmin}
    return &mfaStateWorker{home:home,lock:file},nil
}
func openMFAFile(path string,flags int,mode os.FileMode,max int64)(*os.File,error){
    fd,err:=syscall.Open(path,flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,uint32(mode));if err!=nil{if err==syscall.ENOENT{return nil,os.ErrNotExist};return nil,errMFAAdmin}
    file:=os.NewFile(uintptr(fd),path);st,err:=file.Stat()
    if err!=nil{file.Close();return nil,errMFAAdmin};stat,ok:=st.Sys().(*syscall.Stat_t)
    if !ok||!st.Mode().IsRegular()||stat.Uid!=uint32(os.Geteuid())||stat.Nlink!=1||st.Size()>max||(st.Mode().Perm()!=mode&&!(mode==0400&&st.Mode().Perm()==0600)){file.Close();return nil,errMFAAdmin}
    return file,nil
}
func(w *mfaStateWorker)read(name string,mode os.FileMode,max int64)([]byte,error){
    file,err:=openMFAFile(filepath.Join(w.home,name),syscall.O_RDONLY,mode,max);if err!=nil{return nil,err};defer file.Close()
    data,err:=io.ReadAll(io.LimitReader(file,max+1));if err!=nil||int64(len(data))>max{return nil,errMFAAdmin};return data,nil
}
func(w *mfaStateWorker)counter()(int64,error){
    data,err:=w.read("mfa.counter",0600,32);if os.IsNotExist(err){return -1,nil};if err!=nil{return 0,err}
    value,err:=strconv.ParseInt(strings.TrimSpace(string(data)),10,64);if err!=nil||value< -1||value>9007199254740991{return 0,errMFAAdmin};return value,nil
}
func(w *mfaStateWorker)key()([]byte,error){
    key,err:=w.read("mfa.key",0400,20);if os.IsNotExist(err){return nil,nil};if err!=nil||len(key)!=20{return nil,errMFAAdmin};return key,nil
}
func(w *mfaStateWorker)write(name string,data []byte,mode os.FileMode)error{
    // This worker always runs as the state owner, never root.
    target:=filepath.Join(w.home,name)
    if file,err:=openMFAFile(target,syscall.O_RDONLY,mode,32);err==nil{file.Close()}else if !os.IsNotExist(err){return err}
    file,err:=os.CreateTemp(w.home,".mfa-write-");if err!=nil{return errMFAAdmin};defer os.Remove(file.Name())
    if err=file.Chmod(mode);err==nil{_,err=file.Write(data)};if err==nil{err=file.Sync()};closeErr:=file.Close();if err==nil{err=closeErr}
    if err==nil{err=os.Rename(file.Name(),target)};if err!=nil{return errMFAAdmin}
    dir,err:=os.Open(w.home);if err!=nil{return errMFAAdmin};defer dir.Close();if dir.Sync()!=nil{return errMFAAdmin};return nil
}
func(w *mfaStateWorker)persist(name string,data []byte,mode os.FileMode)error{if w.replace!=nil{return w.replace(name,data,mode)};return w.write(name,data,mode)}
func(w *mfaStateWorker)exclusive()(func(),error){
    for _,name:=range []string{"service.sock","backend.sock"}{
        conn,err:=net.DialTimeout("unix",filepath.Join(w.home,name),200*time.Millisecond)
        if err==nil{conn.Close();return nil,errMFAAdmin}
    }
    file,err:=openMFAFile(filepath.Join(w.home,"go-core.lock"),syscall.O_RDWR|syscall.O_CREAT,0600,0);if err!=nil{return nil,err}
    if syscall.Flock(int(file.Fd()),syscall.LOCK_EX|syscall.LOCK_NB)!=nil{file.Close();return nil,errMFAAdmin}
    return func(){file.Close()},nil
}
func(w *mfaStateWorker)commit(key []byte,counter int64)(bool,error){
    if len(key)!=20||counter<0||counter>9007199254740991||w.changed{return true,errMFAAdmin}
    unlock,err:=w.exclusive();if err!=nil{return true,err};defer unlock()
    w.previous,err=w.key();if err!=nil{return true,err};w.previousCounter,err=w.counter();if err!=nil{return true,err}
    if counter<w.previousCounter{counter=w.previousCounter}
    w.changed=true
    // Counter first means interruption can only invalidate more codes, never replay one.
    if err=w.persist("mfa.counter",[]byte(strconv.FormatInt(counter,10)),0600);err==nil{err=w.persist("mfa.key",key,0400)}
    if err!=nil{restore:=w.restore();return restore==nil,errMFAAdmin};return true,nil
}
func(w *mfaStateWorker)restore()error{
    if !w.changed{return nil}
    current,err:=w.counter();if err!=nil{return err};if current<w.previousCounter{current=w.previousCounter}
    if err=w.persist("mfa.counter",[]byte(strconv.FormatInt(current,10)),0600);err!=nil{return err}
    if w.previous!=nil{return w.persist("mfa.key",w.previous,0400)}
    if err=os.Remove(filepath.Join(w.home,"mfa.key"));err!=nil&&!os.IsNotExist(err){return errMFAAdmin}
    dir,err:=os.Open(w.home);if err!=nil{return errMFAAdmin};defer dir.Close();return dir.Sync()
}
func(w *mfaStateWorker)rollback()error{
    unlock,err:=w.exclusive();if err!=nil{return err};defer unlock();return w.restore()
}
func runMFAStateWorker(home string,in io.Reader,out io.Writer)error{
    worker,err:=openMFAState(home);if err!=nil{return err};defer worker.lock.Close()
    scanner:=bufio.NewScanner(in);scanner.Buffer(make([]byte,2048),2048);encoder:=json.NewEncoder(out)
    for scanner.Scan(){
        var request mfaStateRequest;reply:=mfaStateReply{Safe:true}
        if json.Unmarshal(scanner.Bytes(),&request)!=nil{return errMFAAdmin}
        switch request.Operation{
        case "inspect":key,e:=worker.key();reply.OK=e==nil;reply.Registered=len(key)!=0
        case "commit":key,e:=hex.DecodeString(request.Key);if e==nil{reply.Safe,e=worker.commit(key,request.Counter)};reply.OK=e==nil
        case "rollback":e:=worker.rollback();reply.OK=e==nil;reply.Safe=e==nil
        default:return errMFAAdmin
        }
        if encoder.Encode(reply)!=nil{return errMFAAdmin}
    };if scanner.Err()!=nil{return errMFAAdmin};return nil
}
