package agentruntime

import (
    "agenux-cli/internal/platform"
    "context"
    "time"
    "crypto/sha256"
    "encoding/json"
    "errors"
    "fmt"
    "os"
    "slices"
    "path/filepath"
    "regexp"
    "syscall"

    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
)

const deployedVersion = "deployed"

var semanticVersion = regexp.MustCompile("^[0-9]+[.][0-9]+[.][0-9]+$")
type RuntimeRevisions struct {
    Root string
    Native adapter.Profile
}
type RuntimeRevisionStatus struct {
    Active string `json:"active"`
    AutoUpgrade bool `json:"autoUpgrade"`
    Previous string `json:"previous,omitempty"`
    InUse []string `json:"inUse,omitempty"`
}
type selectionState struct { Active,Previous string }

func RevisionRoot(n adapter.Profile,uid uint32)string{
    return filepath.Join(n.DataRoot,fmt.Sprintf(".agenux-%s-%d",n.Type,uid))
}
func PrivateRuntimeDir(path string,mode os.FileMode) error {
    if err:=os.Mkdir(path,mode);err!=nil&&!os.IsExist(err){return err}
    if err:=platform.RootPath(path,true);err!=nil{return err}
    // systemd normally starts the broker with umask 0077.
    return os.Chmod(path,mode)
}
func(r RuntimeRevisions) Init() error {
    if err:=PrivateRuntimeDir(r.Root,0755);err!=nil{return err}
    for _,name:=range []string{"tasks","leases"}{if err:=PrivateRuntimeDir(filepath.Join(r.Root,name),0700);err!=nil{return err}}
    return nil
}
func(r RuntimeRevisions) selection()(selectionState,error){return r.readSelection(true)}
func(r RuntimeRevisions) readSelection(allowMissing bool)(selectionState,error){
    var s selectionState
    b,err:=os.ReadFile(filepath.Join(r.Root,"selection.json"))
    if allowMissing&&os.IsNotExist(err){return selectionState{Active:deployedVersion},nil}
    if err!=nil{return s,err}
    if json.Unmarshal(b,&s)!=nil||!r.validRevision(s.Active)||!r.validRevision(s.Previous){return s,errors.New("invalid runtime selection")}
    return s,nil
}
func AtomicRuntimeFile(path string,data []byte)error{return writeRuntimeFile(path,data,0600)}
func writeRuntimeFile(path string,data []byte,mode os.FileMode)error{
    f,err:=os.CreateTemp(filepath.Dir(path),".pending-");if err!=nil{return err}
    defer os.Remove(f.Name())
    if err=f.Chmod(mode);err!=nil{f.Close();return err}
    if _,err=f.Write(data);err==nil{err=f.Sync()}
    closeErr:=f.Close();if err!=nil{return err};if closeErr!=nil{return closeErr}
    if err=os.Rename(f.Name(),path);err!=nil{return err}
    d,err:=os.Open(filepath.Dir(path));if err!=nil{return err};defer d.Close();return d.Sync()
}
func(r RuntimeRevisions) activate(from,to string)error{
    data,err:=json.Marshal(selectionState{Active:to,Previous:from});if err!=nil{return err}
    // This pointer contains only two validated versions. Text workers can read it
    // without access to the private task pins, credentials or control socket.
    if !r.validRevision(from)||!r.validRevision(to){return ErrIsolation}
    return writeRuntimeFile(filepath.Join(r.Root,"selection.json"),data,0644)
}
func RuntimeLock(path string,how int)(*os.File,error){
    f,err:=os.OpenFile(path,os.O_CREATE|os.O_RDWR,0600);if err!=nil{return nil,err}
    if err=syscall.Flock(int(f.Fd()),how);err!=nil{f.Close();return nil,err}
    return f,nil
}
func(r RuntimeRevisions) changeLock()(*os.File,error){
    if err:=r.Init();err!=nil{return nil,err}
    return RuntimeLock(filepath.Join(r.Root,"upgrade.lock"),syscall.LOCK_EX|syscall.LOCK_NB)
}
func(r RuntimeRevisions) entry(v string)string{
    if adapter.Lookup(r.Native.Type).ExecutableRuntime(){if v==deployedVersion{return r.Native.Executable};return filepath.Join(r.Root,v,"node_modules",r.Native.Type)}
    if v==deployedVersion{return r.Native.PiEntry}
    return filepath.Join(r.Root,v,adapter.Lookup(r.Native.Type).Package.Entry)
}
func(r RuntimeRevisions) version(v string)string{
    if v!=deployedVersion{return v}
    if def:=adapter.Lookup(r.Native.Type);def.ExecutableRuntime(){
        if os.Geteuid()!=0||platform.RootPath(r.Native.Executable,false)!=nil{return v}
        sandbox,err:=newSandbox();if err!=nil{return v};defer os.RemoveAll(sandbox.dir)
        ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second);defer cancel()
        if version,err:=probeBinary(ctx,sandbox,r.Native.Executable,def);err==nil{return version}
        return v
    }
    // Older Pi entry layouts can still run with their original profile.
    dir:=filepath.Dir(r.Native.PiEntry)
    for i:=0;i<5;i++{
        raw,err:=os.ReadFile(filepath.Join(dir,"package.json"));var pkg struct{Name,Version string}
        if err==nil&&json.Unmarshal(raw,&pkg)==nil&&pkg.Name==adapter.Lookup(r.Native.Type).Package.Name&&semanticVersion.MatchString(pkg.Version){return pkg.Version}
        dir=filepath.Dir(dir)
    }
    return deployedVersion
}
func(r RuntimeRevisions) Status()(RuntimeRevisionStatus,error){
    var out RuntimeRevisionStatus
    s,err:=r.selection();if err!=nil{return out,err}
    out.AutoUpgrade,err=r.autoEnabled();if err!=nil{return out,err}
    out.Active=r.version(s.Active);out.Previous=r.version(s.Previous)
    dirs,err:=os.ReadDir(r.Root)
    if err!=nil&&!os.IsNotExist(err){return out,err}
    for _,dir:=range dirs{
        if !dir.IsDir()||!releaseVersion(adapter.Lookup(r.Native.Type),dir.Name()){continue}
        lock,err:=r.reader(dir.Name(),syscall.LOCK_EX|syscall.LOCK_NB)
        if errors.Is(err,syscall.EWOULDBLOCK){out.InUse=append(out.InUse,dir.Name());continue}
        if err!=nil{return out,err};lock.Close()
    }
    entries,err:=os.ReadDir(filepath.Join(r.Root,"leases"));if os.IsNotExist(err){return out,nil};if err!=nil{return out,err}
    for _,entry:=range entries{
        f,err:=RuntimeLock(filepath.Join(r.Root,"leases",entry.Name()),syscall.LOCK_EX|syscall.LOCK_NB)
        if errors.Is(err,syscall.EWOULDBLOCK){v:=r.version(entry.Name());if !slices.Contains(out.InUse,v){out.InUse=append(out.InUse,v)};continue}
        if err!=nil{return out,err};f.Close()
    }
    return out,nil
}
func(r RuntimeRevisions) Rollback()error{
    lock,err:=r.changeLock();if err!=nil{return err};defer lock.Close()
    s,err:=r.selection();if err!=nil{return err};if s.Previous==""{return errors.New("no previous runtime revision")}
    if s.Previous!=deployedVersion{if err=verifyRuntimeTree(filepath.Join(r.Root,s.Previous));err!=nil{return err}}
    if err=platform.RootPath(r.entry(s.Previous),false);err!=nil{return err}
    if err=r.setAuto(false);err!=nil{return err}
    return r.activate(s.Active,s.Previous)
}
// The validated deployment profile remains the identity of legacy session bindings.
// Only the broker substitutes the concrete CLI path, after validating the caller's plan.

// Both brokers pin a revision for a complete invocation. The text broker
// never opens the privileged lease directory or creates a persistent task pin.
func(r RuntimeRevisions)reader(v string,how int)(*os.File,error){
    f,err:=os.Open(filepath.Join(r.Root,v));if err!=nil{return nil,err}
    if err=syscall.Flock(int(f.Fd()),how);err!=nil{f.Close();return nil,err}
    return f,nil
}
func(r RuntimeRevisions)Acquire(taskKey string,realm identity.Realm)(string,func(),error){
    noop:=func(){}
    def:=adapter.Lookup(r.Native.Type)
    switch realm{
    case identity.Personal:
        if !def.System()||taskKey!=""{return "",noop,ErrIsolation}
    case identity.Delegated:
        if !def.System()||!def.Tasks||taskKey==""{return "",noop,ErrIsolation}
    case identity.Consumer:
        if !def.System()||def.Text==adapter.NoText||taskKey!=""{return "",noop,ErrIsolation}
    default:return "",noop,ErrIsolation
    }
    text:=realm==identity.Consumer
    if r.Root==""{
        if text{return "",noop,ErrIsolation}
        return r.entry(deployedVersion),noop,nil
    }
    // A named binding has the same trusted deployed executable as SSH.
    if text{
        if r.Native.Executable==""||platform.RootPath(r.Root,true)!=nil{return "",noop,ErrIsolation}
        selector:=filepath.Join(r.Root,"selection.json")
        if _,err:=os.Lstat(selector);!os.IsNotExist(err){
            if platform.RootPath(selector,false)!=nil{return "",noop,ErrIsolation}
        }
    }
    s,err:=r.selection();if err!=nil{return "",noop,err}
    v:=s.Active
    if taskKey!=""{
        key:=sha256.Sum256([]byte(taskKey));path:=filepath.Join(r.Root,"tasks",fmt.Sprintf("%x",key))
        lock,err:=RuntimeLock(filepath.Join(r.Root,"tasks.lock"),syscall.LOCK_EX);if err!=nil{return "",noop,err};defer lock.Close()
        data,err:=os.ReadFile(path)
        if os.IsNotExist(err){if err=AtomicRuntimeFile(path,[]byte(v));err!=nil{return "",noop,err}}else if err!=nil{return "",noop,err}else{v=string(data);if !r.validRevision(v){return "",noop,ErrIsolation}}
    }
    path:=r.entry(v);if err=platform.RootPath(path,false);err!=nil{return "",noop,err}
    if text{
        if v==deployedVersion{return path,noop,nil}
        lock,err:=r.reader(v,syscall.LOCK_SH|syscall.LOCK_NB);if err!=nil{return "",noop,err}
        return path,func(){lock.Close()},nil
    }
    f,err:=RuntimeLock(filepath.Join(r.Root,"leases",v),syscall.LOCK_SH);if err!=nil{return "",noop,err}
    return path,func(){f.Close()},nil
}
