package deployment

import (
    "agenux-cli/internal/execution"
    "bytes"
    "encoding/json"
    "io"
    "os"
    "path/filepath"
    "syscall"
)

// The journal directory is provisioned separately from the release being
// replaced, so a release rollback cannot erase its own recovery record.
type FileInstallJournal struct{file *SSHFile}
func OpenInstallJournal(directory string)(*FileInstallJournal,error){
    if os.Geteuid()!=0||execution.ValidateAdministratorPath(directory,true)!=nil{return nil,ErrInstallPlan}
    return openInstallJournal(directory,0)
}
func openInstallJournal(directory string,owner uint32)(*FileInstallJournal,error){
    if !filepath.IsAbs(directory)||filepath.Clean(directory)!=directory{return nil,ErrInstallPlan}
    info,err:=os.Lstat(directory);if err!=nil{return nil,err};stat,ok:=info.Sys().(*syscall.Stat_t)
    if !ok||!info.IsDir()||stat.Uid!=owner||info.Mode().Perm()!=0700{return nil,ErrInstallPlan}
    path:=filepath.Join(directory,"install-transaction.json")
    fd,err:=syscall.Open(path+".lock",syscall.O_RDWR|syscall.O_CREAT|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0600);if err!=nil{return nil,err}
    lock:=os.NewFile(uintptr(fd),"installation transaction lock");fail:=func()(*FileInstallJournal,error){lock.Close();return nil,ErrInstallPlan}
    st,err:=lock.Stat();if err!=nil{return fail()};stat,ok=st.Sys().(*syscall.Stat_t)
    if !ok||!st.Mode().IsRegular()||stat.Uid!=owner||stat.Nlink!=1||st.Mode().Perm()!=0600||st.Size()!=0{return fail()}
    if syscall.Flock(fd,syscall.LOCK_EX|syscall.LOCK_NB)!=nil{return fail()}
    journal:=&FileInstallJournal{file:&SSHFile{path:path,owner:owner,lock:lock}}
    if _,err=journal.Load();err!=nil{journal.Close();return nil,err};return journal,nil
}
func(j *FileInstallJournal)Close()error{return j.file.Close()}
func(j *FileInstallJournal)Load()(InstallState,error){
    var state InstallState;data,_,err:=j.file.readFile(j.file.path,4096,true)
    if os.IsNotExist(err){return state,nil};if err!=nil{return state,err}
    decoder:=json.NewDecoder(bytes.NewReader(data));decoder.DisallowUnknownFields()
    if decoder.Decode(&state)!=nil||decoder.Decode(new(any))!=io.EOF||!validInstallState(state){return InstallState{},ErrInstallPlan};return state,nil
}
func(j *FileInstallJournal)Store(state InstallState)error{
    if !validInstallState(state){return ErrInstallPlan}
    old,err:=j.Load();if err!=nil{return err}
    if old.Version!=0&&(old.Instance!=state.Instance||old.PlanDigest!=state.PlanDigest||old.Status=="rolled-back"){return ErrInstallPending}
    if old.Status=="committed"&&(state.Status!="rolling-back"||state.Completed!=old.Completed||state.Pending!=""||state.RollbackNext!=old.Completed-1){return ErrInstallPending}
    data,err:=json.Marshal(state);if err!=nil{return err}
    return j.file.replace(j.file.path,data,0600,j.file.owner,uint32(os.Getegid()))
}
