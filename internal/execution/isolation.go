//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "bytes"
    "encoding/json"
    "errors"
    "io"
    "net/url"
    "os"
    "os/exec"
    "os/user"
    "path/filepath"
    "strconv"
    "strings"
    "syscall"
    "sync"
)

var ErrIsolation=errors.New("EXECUTION_ISOLATION_UNAVAILABLE")
type IsolatedProfile struct {
    TaskExecutor *TaskIdentity `json:"taskExecutor,omitempty"`
    SSHLogin bool `json:"sshLogin,omitempty"`
    groups []uint32
    Principal string `json:"principal"`
    UID uint32 `json:"uid"`
    GID uint32 `json:"gid"`
    Username string `json:"username"`
    Home string `json:"home"`
    Native adapter.Profile `json:"native"`
    History []adapter.HistorySource `json:"history,omitempty"`
    External []adapter.ExternalTarget `json:"external,omitempty"`
    Tasks []FixedTaskProfile `json:"tasks,omitempty"`
}
// TaskIdentity is read only from the administrator-owned broker policy.
type TaskIdentity struct {
    Username string `json:"username"`
    UID uint32 `json:"uid"`
    GID uint32 `json:"gid"`
    Home string `json:"home"`
}

func(p IsolatedProfile) fixedExecutor()(IsolatedProfile,error){
    t:=p.TaskExecutor
    if t==nil{
        if p.SSHLogin{return IsolatedProfile{},ErrIsolation}
        return p,nil
    }
    p.Username,p.UID,p.GID,p.Home=t.Username,t.UID,t.GID,t.Home
    p.SSHLogin=false;p.groups=nil
    // Keep non-identity runtime settings; never inherit the owner's config directories.
    environment:=[]string{"HOME="+t.Home}
    for _,entry:=range p.Native.Environment{
        key,_,_:=strings.Cut(entry,"=")
        switch key{case "PATH","TERM","LANG","LC_ALL","HTTP_PROXY","HTTPS_PROXY","http_proxy","https_proxy":environment=append(environment,entry)}
    }
    p.Native.Environment=environment
    return p,nil
}
type isolationDocument struct {Version int `json:"version"`;ControlUID uint32 `json:"controlUid"`;ControlGID uint32 `json:"controlGid"`;ChannelRoot string `json:"channelRoot,omitempty"`;Profiles []IsolatedProfile `json:"profiles"`}
type IsolatedPolicy struct{manageRuntime bool;controlUID,controlGID uint32;channelRoot string;profiles map[string]IsolatedProfile;mu sync.Mutex;active map[string]bool}

// The privileged launcher reads this policy itself. It is never provided in an
// A2X request. No fallback to the controller's UID exists on any failure.
func LoadIsolatedPolicy(path string)(*IsolatedPolicy,error){
    if os.Geteuid()!=0||!filepath.IsAbs(path)||filepath.Clean(path)!=path{return nil,ErrIsolation}
    if err:=rootPath(filepath.Dir(path),true);err!=nil{return nil,err}
    fd,err:=syscall.Open(path,syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0);if err!=nil{return nil,ErrIsolation}
    f:=os.NewFile(uintptr(fd),path);defer f.Close();st,err:=f.Stat();if err!=nil{return nil,ErrIsolation};stat,ok:=st.Sys().(*syscall.Stat_t)
    if !ok||!st.Mode().IsRegular()||stat.Uid!=0||stat.Nlink!=1||st.Mode().Perm()!=0600||st.Size()>65536||!noExtendedACL(path){return nil,ErrIsolation}
    data,err:=io.ReadAll(io.LimitReader(f,65537));if err!=nil||len(data)>65536{return nil,ErrIsolation}
    doc,err:=parseIsolation(data);if err!=nil{return nil,err}
    control,err:=user.LookupId(strconv.FormatUint(uint64(doc.ControlUID),10));if err!=nil||control.Gid!=strconv.FormatUint(uint64(doc.ControlGID),10){return nil,ErrIsolation}
    p:=&IsolatedPolicy{manageRuntime:true,controlUID:doc.ControlUID,controlGID:doc.ControlGID,channelRoot:doc.ChannelRoot,profiles:map[string]IsolatedProfile{}}
    if doc.ChannelRoot!=""&&channelRoot(doc.ChannelRoot,doc.ControlUID)!=nil{return nil,ErrIsolation}
    for _,profile:=range doc.Profiles{
        account,err:=user.LookupId(strconv.FormatUint(uint64(profile.UID),10));if err!=nil||account.Username!=profile.Username||account.Gid!=strconv.FormatUint(uint64(profile.GID),10){return nil,ErrIsolation}
        if t:=profile.TaskExecutor;t!=nil{
            a,e:=user.LookupId(strconv.FormatUint(uint64(t.UID),10))
            if e!=nil||a.Username!=t.Username||a.HomeDir!=t.Home||a.Gid!=strconv.FormatUint(uint64(t.GID),10)||ownedHome(t.Home,t.UID)!=nil{return nil,ErrIsolation}
        }
        if profile.SSHLogin{
            if account.HomeDir!=profile.Home{return nil,ErrIsolation}
            groups,e:=account.GroupIds();if e!=nil{return nil,e}
            for _,group:=range groups{
                gid,e:=strconv.ParseUint(group,10,32);if e!=nil||uint32(gid)==doc.ControlGID{return nil,ErrIsolation}
                if uint32(gid)!=profile.GID{profile.groups=append(profile.groups,uint32(gid))}
            }
        }
        if rootPath(profile.Native.Executable,false)!=nil||rootPath(profile.Native.DataRoot,true)!=nil||profile.validateHome()!=nil{return nil,ErrIsolation}
        if profile.Native.Type=="pi"&&(rootPath(profile.Native.PiEntry,false)!=nil||rootPath(profile.Native.Bridge,false)!=nil){return nil,ErrIsolation}
        for _,fixed:=range profile.Tasks{if rootPath(fixed.Executable,false)!=nil||rootPath(fixed.Directory,true)!=nil||fixed.PDFExecutable!=""&&rootPath(fixed.PDFExecutable,false)!=nil{return nil,ErrIsolation}}
        for _,target:=range profile.External{if rootPath(target.CredentialFile,false)!=nil{return nil,ErrIsolation}}
        p.profiles[profile.Principal]=profile
    }
    return p,nil
}
func parseIsolation(data []byte)(isolationDocument,error){
    var d isolationDocument;decoder:=json.NewDecoder(bytes.NewReader(data));decoder.DisallowUnknownFields()
    if decoder.Decode(&d)!=nil||decoder.Decode(new(any))!=io.EOF||d.Version!=1||d.ControlUID==0||d.ControlGID==0||len(d.Profiles)==0||len(d.Profiles)>128{return d,ErrIsolation}
    principals:=map[string]bool{};uids:=map[uint32]bool{};gids:=map[uint32]bool{};loginGroups:=map[uint32]bool{}
    for _,p:=range d.Profiles{
        n:=p.Native
        if !identity.ValidPrincipalID(p.Principal)||principals[p.Principal]||p.UID==0||p.UID==d.ControlUID||p.GID==0||p.GID==d.ControlGID||(gids[p.GID] && (!p.SSHLogin || !loginGroups[p.GID]))||uids[p.UID]||p.Username==""{return d,ErrIsolation}
        if p.SSHLogin && len(p.Tasks)>0 && p.TaskExecutor==nil{return d,ErrIsolation}
        loginGroups[p.GID]=p.SSHLogin
        principals[p.Principal]=true;uids[p.UID]=true;gids[p.GID]=true
        for _,path:=range []string{p.Home,n.Executable,n.DataRoot}{if !filepath.IsAbs(path)||filepath.Clean(path)!=path||strings.ContainsRune(path,0){return d,ErrIsolation}}
        if n.Type!="pi"&&n.Type!="opencode"{return d,ErrIsolation}
        if n.Type=="pi"{for _,path:=range []string{n.PiEntry,n.Bridge}{if !filepath.IsAbs(path)||filepath.Clean(path)!=path||strings.ContainsRune(path,0){return d,ErrIsolation}}}else if n.PiEntry!=""||n.Bridge!=""{return d,ErrIsolation}
        // Configuration paths are pinned to this execution identity; arbitrary
        // environment injection remains forbidden.
        seen:=map[string]bool{}
        for _,entry:=range n.Environment{
            key,value,ok:=strings.Cut(entry,"=");if !ok||seen[key]||strings.ContainsRune(entry,0){return d,ErrIsolation};seen[key]=true
            switch key{case "HOME":if value!=p.Home{return d,ErrIsolation};case "XDG_DATA_HOME":if n.Type!="opencode"||value!=filepath.Join(n.DataRoot,p.Principal,".xdg-data"){return d,ErrIsolation};case "PI_CODING_AGENT_DIR":if n.Type!="pi"||value!=filepath.Join(n.DataRoot,p.Principal,".pi-config"){return d,ErrIsolation};case "XDG_CONFIG_HOME":if n.Type!="opencode"||value!=filepath.Join(n.DataRoot,p.Principal,".xdg-config"){return d,ErrIsolation};case "TERM":if value!="xterm-256color"{return d,ErrIsolation};case "LANG","LC_ALL":if value!="C"&&value!="C.UTF-8"&&value!="en_US.UTF-8"{return d,ErrIsolation};case "PATH":if value!="/usr/bin:/bin"{return d,ErrIsolation};case "HTTP_PROXY","HTTPS_PROXY","http_proxy","https_proxy":if !validExecutionProxy(value){return d,ErrIsolation};default:return d,ErrIsolation}
        }
        if !seen["HOME"]{return d,ErrIsolation}
        sources:=map[string]bool{};if len(p.History)>128{return d,ErrIsolation};for _,source:=range p.History{if adapter.ValidateHistorySource(source)!=nil||source.Principal!=p.Principal||source.Type!=n.Type||sources[source.ID]{return d,ErrIsolation};sources[source.ID]=true}
        targets:=map[string]bool{};if len(p.External)>128{return d,ErrIsolation};for _,target:=range p.External{if _,err:=adapter.ExternalFingerprint(target);err!=nil||target.Principal!=p.Principal||target.Executable!=n.Executable||n.Type!="opencode"||targets[target.ID]{return d,ErrIsolation};targets[target.ID]=true}
        names:=map[string]bool{};if len(p.Tasks)>64{return d,ErrIsolation};for _,fixed:=range p.Tasks{if !validFixedProfile(fixed)||names[fixed.Name]{return d,ErrIsolation};names[fixed.Name]=true}
    }
    for _,profile:=range d.Profiles{
        t:=profile.TaskExecutor;if t==nil{continue}
        if !profile.SSHLogin||len(profile.Tasks)==0||t.Username==""||!filepath.IsAbs(t.Home)||filepath.Clean(t.Home)!=t.Home||t.UID==0||t.GID==0||t.UID==d.ControlUID||t.GID==d.ControlGID||uids[t.UID]||gids[t.GID]{return d,ErrIsolation}
        uids[t.UID]=true;gids[t.GID]=true
    }
    return d,nil
}
// Proxies are explicit administrator policy, never inherited from a login shell.
// Reject credentials and URL decorations so the setting cannot carry secrets or
// inject unrelated runtime options. TLS verification remains enabled.
func validExecutionProxy(value string)bool{
    if len(value)>2048||strings.ContainsAny(value," \t\r\n"){return false}
    proxy,err:=url.Parse(value);if err!=nil||proxy.Opaque!=""||proxy.User!=nil||proxy.Hostname()==""||proxy.Path!=""||proxy.RawQuery!=""||proxy.ForceQuery||proxy.Fragment!=""{return false}
    if proxy.Scheme!="http"&&proxy.Scheme!="https"{return false}
    if port:=proxy.Port();port!=""{number,err:=strconv.Atoi(port);if err!=nil||number<1||number>65535{return false}}
    return true
}
// All path ancestors are root-owned and not writable by execution users. This
// deliberately rejects symlinked runtimes and user-writable Homebrew installs.
func rootPath(path string,directory bool)error{
    if !filepath.IsAbs(path)||filepath.Clean(path)!=path{return ErrIsolation}
    st,err:=os.Lstat(path);if err!=nil{return ErrIsolation};stat,ok:=st.Sys().(*syscall.Stat_t)
    if !ok||stat.Uid!=0||st.Mode().Perm()&0022!=0||st.Mode()&(os.ModeSymlink|os.ModeSetuid|os.ModeSetgid)!=0||directory&&!st.IsDir()||!directory&&!st.Mode().IsRegular(){return ErrIsolation}
    if !noExtendedACL(path){return ErrIsolation}
    if path!="/"{return rootPath(filepath.Dir(path),true)};return nil
}
func(p IsolatedProfile) credential()*syscall.Credential{
    return &syscall.Credential{Uid:p.UID,Gid:p.GID,Groups:p.groups}
}
func(p IsolatedProfile) validateHome()error{return validateExecutionHome(p.Home,p.UID,p.SSHLogin)}
func validateExecutionHome(path string,uid uint32,login bool)error{
    if !login{return ownedHome(path,uid)}
    account,err:=user.LookupId(strconv.FormatUint(uint64(uid),10))
    if err!=nil||uid==0||account.HomeDir!=path||rootPath(filepath.Dir(path),true)!=nil{return ErrIsolation}
    st,err:=os.Lstat(path)
    if err!=nil||!st.IsDir()||st.Sys().(*syscall.Stat_t).Uid!=uid||st.Mode().Perm()&0022!=0{return ErrIsolation}
    return nil
}
func ownedHome(path string,uid uint32)error{
    if rootPath(filepath.Dir(path),true)!=nil{return ErrIsolation}
    st,err:=os.Lstat(path);if err!=nil{return ErrIsolation};stat,ok:=st.Sys().(*syscall.Stat_t)
    if !ok||!st.IsDir()||stat.Uid!=uid||st.Mode().Perm()!=0700||!noExtendedACL(path){return ErrIsolation};return nil
}
// Start only runs inside the root launcher. The caller is separately required
// to pass kernel peer-UID authorization against ControlUID before invoking it.
// The public core must not run as root to call this method directly.
func (p *IsolatedPolicy) Start(owner identity.Principal,sid string,plan adapter.Plan,cols,rows int)(*LocalPTY,error){return p.startRun(owner,sid,plan,cols,rows,nil)}
func (p *IsolatedPolicy) startRun(owner identity.Principal,sid string,plan adapter.Plan,cols,rows int,run *RunSpec)(*LocalPTY,error){
    if os.Geteuid()!=0||p==nil||!identity.ValidPrincipalID(sid){return nil,ErrIsolation}
    profile,ok:=p.profiles[owner.ID];if !ok{return nil,ErrIsolation};n:=profile.Native
    expected,err:=nativePlanArguments(n,owner.ID,sid,plan);if err!=nil{return nil,err}
    if rootPath(n.Executable,false)!=nil||rootPath(n.DataRoot,true)!=nil||profile.validateHome()!=nil{return nil,ErrIsolation}
    if n.Type=="pi"&&(rootPath(n.PiEntry,false)!=nil||rootPath(n.Bridge,false)!=nil){return nil,ErrIsolation}
    if plan.ProjectID!=""&&validateProjectDirectory(profile,owner.ID,plan.ProjectID)!=nil{return nil,ErrIsolation}
    if prepareExecutionDirectory(profile,owner.ID,sid)!=nil{return nil,ErrIsolation}
    if p.validateRun(run)!=nil||run!=nil&&n.Type!="pi"{return nil,ErrIsolation}
    entry,release,err:=p.acquireRuntime(n,"");if err!=nil{return nil,err};if n.Type=="pi"{expected[0]=entry}
    executable:=n.Executable;if n.Type=="opencode"{executable=entry}
    command:=exec.Command(executable,expected...);command.Dir=plan.Directory;command.Env=append([]string{},n.Environment...)
    if run!=nil{command.Env=append(command.Env,"AGENUX_TOOL_SOCKET="+run.Socket,"AGENUX_TOOL_TOKEN="+run.Token,"AGENUX_TOOLS="+run.Catalog)}
    credential:=profile.credential()
    terminal,err:=startPTY(command,cols,rows,credential);if err!=nil{release();return nil,err}
    if p.manageRuntime{go func(){terminal.Wait();release()}()}else{release()}
    return terminal,nil
}
func validOpenCodeID(id string)bool{
    if !strings.HasPrefix(id,"ses_")||len(id)<5||len(id)>124{return false}
    for _,c:=range id[4:]{if !(c>='a'&&c<='z'||c>='A'&&c<='Z'||c>='0'&&c<='9'||c=='_'||c=='-'){return false}};return true
}

func prepareExecutionDirectory(profile IsolatedProfile,principal,sid string)error{
    {
        for _,entry:=range profile.Native.Environment{key,directory,_:=strings.Cut(entry,"=");if key=="XDG_DATA_HOME"||key=="XDG_CONFIG_HOME"||key=="PI_CODING_AGENT_DIR"{
            parent:=filepath.Dir(directory)
            if createTraversableParent(parent)!=nil||rootPath(parent,true)!=nil{return ErrIsolation}
            if err:=os.Mkdir(directory,0700);err==nil{if os.Chown(directory,int(profile.UID),int(profile.GID))!=nil||os.Chmod(directory,0700)!=nil{return ErrIsolation}}else if !os.IsExist(err){return ErrIsolation}
            info,err:=os.Lstat(directory);if err!=nil||!info.IsDir()||info.Mode().Perm()!=0700||info.Sys().(*syscall.Stat_t).Uid!=profile.UID||info.Sys().(*syscall.Stat_t).Gid!=profile.GID||!noExtendedACL(directory){return ErrIsolation}
        }}
    }
    directory:=filepath.Join(profile.Native.DataRoot,principal,sid)
    parent:=filepath.Dir(directory)
    if err:=createTraversableParent(parent);err!=nil{return ErrIsolation}
    if rootPath(parent,true)!=nil{return ErrIsolation}
    if err:=os.Mkdir(directory,0700);err==nil{
        if os.Chown(directory,int(profile.UID),int(profile.GID))!=nil{return ErrIsolation}
    }else if !os.IsExist(err){return ErrIsolation}
    st,err:=os.Lstat(directory);if err!=nil{return ErrIsolation};stat,ok:=st.Sys().(*syscall.Stat_t)
    if !ok||!st.IsDir()||stat.Uid!=profile.UID||stat.Gid!=profile.GID||st.Mode().Perm()!=0700||!noExtendedACL(directory){return ErrIsolation}
    return nil
}

func createTraversableParent(path string)error{err:=os.Mkdir(path,0711);if os.IsExist(err){return nil};if err!=nil{return err};return os.Chmod(path,0711)}

// ValidateAdministratorPath shares the broker's owner, symlink and ACL checks
// with the installer. It grants no execution or mutation capability.
func ValidateAdministratorPath(path string,directory bool)error{return rootPath(path,directory)}

// DeploymentProfiles is available only to the privileged supervisor after full
// policy validation. Copies prevent accidental mutation of broker authority.
func(p *IsolatedPolicy)DeploymentProfiles()(uint32,uint32,string,[]IsolatedProfile,error){
    if os.Geteuid()!=0||p==nil{return 0,0,"",nil,ErrIsolation}
    profiles:=[]IsolatedProfile{}
    for _,source:=range p.profiles{copy:=source;copy.Native.Environment=append([]string{},source.Native.Environment...);copy.Tasks=append([]FixedTaskProfile{},source.Tasks...);copy.External=append([]adapter.ExternalTarget{},source.External...);copy.History=append([]adapter.HistorySource{},source.History...);profiles=append(profiles,copy)}
    return p.controlUID,p.controlGID,p.channelRoot,profiles,nil
}
