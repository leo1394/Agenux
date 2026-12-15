package agentruntime

import (
    "agenux-cli/internal/platform"
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "bytes"
    "encoding/json"
    "errors"
    "io"
    "os"
    "path/filepath"
    "regexp"
    "strings"
    "syscall"
)

// Only the production supervisor publishes these records. Never serialize a
// deployment profile, a user environment, credentials or the broker address.
const runtimeDirectory="/run/agenux-runtimes"
var runtimeName=regexp.MustCompile("^[a-z][a-z0-9-]{0,31}$")
var ErrRuntimeInstance=errors.New("managed runtime instance unavailable or changed")

type RuntimeBinding struct{
    Name,ID,Agent,Root,Executable,PiEntry string
}

func RuntimeNameOK(name string)bool{
    return runtimeName.MatchString(name)&&name!="discover"&&!strings.HasPrefix(name,"go-accept-")
}

func BindingFor(name,id string,uid uint32,profiles []adapter.Profile)(RuntimeBinding,error){
    var b RuntimeBinding
    if !RuntimeNameOK(name)||!identity.ValidPrincipalID(id)||uid==0||len(profiles)==0{return b,ErrIsolation}
    for _,n:=range profiles{
        d:=adapter.Lookup(n.Type)
        if !d.System()||d.Text==adapter.NoText{return RuntimeBinding{},ErrIsolation}
        next:=RuntimeBinding{Name:name,ID:id,Agent:n.Type,Root:RevisionRoot(n,uid),Executable:n.Executable}
        if d.UsesBridge(){next.PiEntry=n.PiEntry}
        if b.ID!=""&&b!=next{return RuntimeBinding{},ErrRuntimeInstance}
        b=next
    }
    return b,nil
}

func(b RuntimeBinding)Revisions()RuntimeRevisions{
    return RuntimeRevisions{Root:b.Root,Native:adapter.Profile{Type:b.Agent,Executable:b.Executable,PiEntry:b.PiEntry}}
}

// PublishRuntime exposes a read-only reference, never a copy of the active
// version. A write lock on the published inode proves the publisher is alive
// even after an unclean shutdown leaves a file behind.
func PublishRuntime(name,id string,uid uint32,profiles []adapter.Profile)(func()error,error){
    if os.Geteuid()!=0{return nil,ErrIsolation}
    b,err:=BindingFor(name,id,uid,profiles);if err!=nil{return nil,err}
    r:=b.Revisions()
    if err=r.Init();err!=nil{return nil,err}
    if err=r.publishSelector();err!=nil{return nil,err}
    if err=PrivateRuntimeDir(runtimeDirectory,0711);err!=nil{return nil,err}
    return publishBinding(runtimeDirectory,b)
}

// Older installations wrote the selector with mode 0600. Republish only
// the two validated version names, leaving private state and leases untouched.
func(r RuntimeRevisions)publishSelector()error{
    path:=filepath.Join(r.Root,"selection.json")
    st,err:=os.Lstat(path)
    if os.IsNotExist(err){return nil}
    if err!=nil||platform.RootPath(path,false)!=nil{return ErrIsolation}
    if st.Mode().Perm()&0004!=0{return nil}
    lock,err:=r.changeLock();if err!=nil{return err};defer lock.Close()
    s,err:=r.readSelection(false);if err!=nil{return err}
    return r.activate(s.Previous,s.Active)
}

func publishBinding(dir string,b RuntimeBinding)(func()error,error){
    path:=filepath.Join(dir,b.Name+".json")
    owner,err:=RuntimeLock(path+".lock",syscall.LOCK_EX|syscall.LOCK_NB)
    if err!=nil{return nil,err}
    f,err:=os.CreateTemp(dir,".binding-")
    if err!=nil{owner.Close();return nil,err}
    lock:=syscall.Flock_t{Type:syscall.F_WRLCK,Whence:io.SeekStart}
    if err=json.NewEncoder(f).Encode(b);err==nil{err=f.Chmod(0644)}
    if err==nil{err=syscall.FcntlFlock(f.Fd(),syscall.F_SETLK,&lock)}
    if err==nil{err=os.Rename(f.Name(),path)}
    if err!=nil{f.Close();os.Remove(f.Name());owner.Close();return nil,err}
    return func()error{return errors.Join(os.Remove(path),f.Close(),owner.Close())},nil
}

func readBinding(path string)(RuntimeBinding,error){
    var b RuntimeBinding
    f,err:=os.Open(path);if err!=nil{return b,ErrRuntimeInstance};defer f.Close()
    raw,err:=io.ReadAll(io.LimitReader(f,16385))
    if err!=nil||len(raw)>16384||!json.Valid(raw){return b,ErrRuntimeInstance}
    dec:=json.NewDecoder(bytes.NewReader(raw));dec.DisallowUnknownFields()
    if dec.Decode(&b)!=nil{return b,ErrRuntimeInstance}
    lock:=syscall.Flock_t{Type:syscall.F_RDLCK,Whence:io.SeekStart}
    if syscall.FcntlFlock(f.Fd(),syscall.F_GETLK,&lock)!=nil||lock.Type!=syscall.F_WRLCK{return b,ErrRuntimeInstance}
    return b,nil
}

func LookupRuntime(name string)(RuntimeBinding,error){
    if !RuntimeNameOK(name){return RuntimeBinding{},ErrRuntimeInstance}
    path:=filepath.Join(runtimeDirectory,name+".json")
    if platform.RootPath(path,false)!=nil{return RuntimeBinding{},ErrRuntimeInstance}
    b,err:=readBinding(path)
    if err!=nil||b.Name!=name||!identity.ValidPrincipalID(b.ID)||platform.RootPath(b.Executable,false)!=nil||platform.RootPath(b.Root,true)!=nil{return RuntimeBinding{},ErrRuntimeInstance}
    if adapter.Lookup(b.Agent).UsesBridge()&&(platform.RootPath(b.PiEntry,false)!=nil||!strings.HasSuffix(b.PiEntry,"/"+adapter.Lookup(b.Agent).Package.Entry)){return RuntimeBinding{},ErrRuntimeInstance}
    return b,nil
}
