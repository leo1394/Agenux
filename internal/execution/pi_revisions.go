package execution

import (
    "crypto/sha256"
    "encoding/json"
    "errors"
    "fmt"
    "os"
    "path/filepath"
    "regexp"
    "syscall"

    "agenux-cli/internal/adapter"
)

const deployedPi = "deployed"
const piPackage = "@earendil-works/pi-coding-agent"
const piCLI = "node_modules/"+piPackage+"/dist/bundle/cli.js"

var piVersion = regexp.MustCompile("^[0-9]+[.][0-9]+[.][0-9]+$")
type RuntimeRevisions struct {
    root string
    native adapter.Profile
}
type RuntimeRevisionStatus struct {
    Active string `json:"active"`
    Previous string `json:"previous,omitempty"`
    InUse []string `json:"inUse,omitempty"`
}
type piSelection struct { Active,Previous string }

func(p *IsolatedPolicy) revisions(profile adapter.Profile) RuntimeRevisions {
    // The production control account and data root survive service binary upgrades.
    return RuntimeRevisions{filepath.Join(profile.DataRoot,fmt.Sprintf(".agenux-%s-%d",profile.Type,p.controlUID)),profile}
}
func(p *IsolatedPolicy) ManagedRuntime(agent string) (RuntimeRevisions,error) {
    var revisions RuntimeRevisions
    for _,profile:=range p.profiles {
        n:=profile.Native
        if n.Type!=agent || agent!="pi" && agent!="opencode" {return revisions,errors.New("incompatible managed runtime profile")}
        if revisions.root!="" && (n.DataRoot!=revisions.native.DataRoot || n.Executable!=revisions.native.Executable || n.PiEntry!=revisions.native.PiEntry || n.Bridge!=revisions.native.Bridge) {return revisions,errors.New("instance has different Pi runtime profiles")}
        revisions=p.revisions(n)
    }
    return revisions,nil
}
func privateRuntimeDir(path string,mode os.FileMode) error {
    if err:=os.Mkdir(path,mode);err!=nil&&!os.IsExist(err){return err}
    if err:=rootPath(path,true);err!=nil{return err}
    // systemd normally starts the broker with umask 0077.
    return os.Chmod(path,mode)
}
func(r RuntimeRevisions) init() error {
    if err:=privateRuntimeDir(r.root,0755);err!=nil{return err}
    for _,name:=range []string{"tasks","leases"}{if err:=privateRuntimeDir(filepath.Join(r.root,name),0700);err!=nil{return err}}
    return nil
}
func validRevision(v string)bool{return v==deployedPi||piVersion.MatchString(v)}
func(r RuntimeRevisions) selection()(piSelection,error){
    var s piSelection
    b,err:=os.ReadFile(filepath.Join(r.root,"selection.json"))
    if os.IsNotExist(err){return piSelection{Active:deployedPi},nil}
    if err!=nil{return s,err}
    if json.Unmarshal(b,&s)!=nil||!validRevision(s.Active)||!validRevision(s.Previous){return s,errors.New("invalid Pi runtime selection")}
    return s,nil
}
func atomicRuntimeFile(path string,data []byte)error{
    f,err:=os.CreateTemp(filepath.Dir(path),".pending-");if err!=nil{return err}
    defer os.Remove(f.Name())
    if _,err=f.Write(data);err==nil{err=f.Sync()}
    closeErr:=f.Close();if err!=nil{return err};if closeErr!=nil{return closeErr}
    if err=os.Rename(f.Name(),path);err!=nil{return err}
    d,err:=os.Open(filepath.Dir(path));if err!=nil{return err};defer d.Close();return d.Sync()
}
func(r RuntimeRevisions) activate(from,to string)error{
    data,err:=json.Marshal(piSelection{Active:to,Previous:from});if err!=nil{return err}
    return atomicRuntimeFile(filepath.Join(r.root,"selection.json"),data)
}
func runtimeLock(path string,how int)(*os.File,error){
    f,err:=os.OpenFile(path,os.O_CREATE|os.O_RDWR,0600);if err!=nil{return nil,err}
    if err=syscall.Flock(int(f.Fd()),how);err!=nil{f.Close();return nil,err}
    return f,nil
}
func(r RuntimeRevisions) changeLock()(*os.File,error){
    if err:=r.init();err!=nil{return nil,err}
    return runtimeLock(filepath.Join(r.root,"upgrade.lock"),syscall.LOCK_EX|syscall.LOCK_NB)
}
func(r RuntimeRevisions) entry(v string)string{
    if r.native.Type=="opencode"{if v==deployedPi{return r.native.Executable};return filepath.Join(r.root,v,"node_modules","opencode")}
    if v==deployedPi{return r.native.PiEntry}
    return filepath.Join(r.root,v,piCLI)
}
func(r RuntimeRevisions) version(v string)string{
    if v!=deployedPi || r.native.Type=="opencode"{return v}
    // Older Pi entry layouts can still run with their original profile.
    dir:=filepath.Dir(r.native.PiEntry)
    for i:=0;i<5;i++{
        raw,err:=os.ReadFile(filepath.Join(dir,"package.json"));var pkg struct{Name,Version string}
        if err==nil&&json.Unmarshal(raw,&pkg)==nil&&pkg.Name==piPackage&&piVersion.MatchString(pkg.Version){return pkg.Version}
        dir=filepath.Dir(dir)
    }
    return deployedPi
}
func(r RuntimeRevisions) Status()(RuntimeRevisionStatus,error){
    var out RuntimeRevisionStatus
    s,err:=r.selection();if err!=nil{return out,err}
    out.Active=r.version(s.Active);out.Previous=r.version(s.Previous)
    entries,err:=os.ReadDir(filepath.Join(r.root,"leases"));if os.IsNotExist(err){return out,nil};if err!=nil{return out,err}
    for _,entry:=range entries{
        f,err:=runtimeLock(filepath.Join(r.root,"leases",entry.Name()),syscall.LOCK_EX|syscall.LOCK_NB)
        if errors.Is(err,syscall.EWOULDBLOCK){out.InUse=append(out.InUse,r.version(entry.Name()));continue}
        if err!=nil{return out,err};f.Close()
    }
    return out,nil
}
func(r RuntimeRevisions) Rollback()error{
    lock,err:=r.changeLock();if err!=nil{return err};defer lock.Close()
    s,err:=r.selection();if err!=nil{return err};if s.Previous==""{return errors.New("no previous Pi revision")}
    if s.Previous!=deployedPi{if err=verifyPiTree(filepath.Join(r.root,s.Previous));err!=nil{return err}}
    if err=rootPath(r.entry(s.Previous),false);err!=nil{return err}
    return r.activate(s.Active,s.Previous)
}
// The validated deployment profile remains the identity of legacy session bindings.
// Only the broker substitutes the concrete CLI path, after validating the caller's plan.
func(p *IsolatedPolicy) acquireRuntime(n adapter.Profile,taskKey string)(string,func(),error){
    noop:=func(){}
    if !p.manageRuntime || n.Type!="pi" && n.Type!="opencode"{if n.Type=="opencode"{return n.Executable,noop,nil};return n.PiEntry,noop,nil}
    r:=p.revisions(n)
    if err:=r.init();err!=nil{return "",noop,err}
    s,err:=r.selection();if err!=nil{return "",noop,err}
    v:=s.Active
    if taskKey!=""{
        key:=sha256.Sum256([]byte(taskKey));path:=filepath.Join(r.root,"tasks",fmt.Sprintf("%x",key))
        lock,err:=runtimeLock(filepath.Join(r.root,"tasks.lock"),syscall.LOCK_EX);if err!=nil{return "",noop,err};defer lock.Close()
        data,err:=os.ReadFile(path)
        if os.IsNotExist(err){if err=atomicRuntimeFile(path,[]byte(v));err!=nil{return "",noop,err}}else if err!=nil{return "",noop,err}else{v=string(data);if !validRevision(v){return "",noop,ErrIsolation}}
    }
    path:=r.entry(v);if err=rootPath(path,false);err!=nil{return "",noop,err}
    f,err:=runtimeLock(filepath.Join(r.root,"leases",v),syscall.LOCK_SH);if err!=nil{return "",noop,err}
    return path,func(){f.Close()},nil
}
