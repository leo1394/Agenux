// Package adapter builds native launch plans from deployment-owned profiles.
// It does not authorize arbitrary executables or launch same-UID processes.
package adapter

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "agenux-cli/internal/store"
    "context"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "errors"
    "os"
    "path/filepath"
    "regexp"
    "strings"
)

var ErrProfile=errors.New("INVALID_NATIVE_PROFILE")
var ErrBinding=errors.New("NATIVE_BINDING_MISMATCH")
var ErrUncertain=errors.New("NATIVE_CREATION_UNCERTAIN")
var ErrNative=errors.New("INVALID_NATIVE_SESSION")
var nativeID=regexp.MustCompile(`^ses_[a-zA-Z0-9_-]{1,120}$`)

// Profile is loaded by the deployment owner, never decoded from A2X params.
// DataRoot must be provisioned for the execution identity, outside control
// state. Filesystem ownership and credential selection belong to the launcher.
type Profile struct {
    Type string
    Executable string
    PiEntry string
    Bridge string
    DataRoot string
    Environment []string
}
type Plan struct {
    Principal string
    Session string
    ProjectID string
    Executable string
    Args []string
    Directory string
    Environment []string
    NativeID string
}
// Creator must run under the selected execution identity. An ambiguous error
// leaves a durable pending record: the adapter must not automatically repeat a
// native session creation that might already have succeeded.
type Creator func(context.Context,Plan)(string,error)
type Native struct{state *store.Store;sessions *session.Repository;profile Profile;fingerprint string;create Creator}
type binding struct {
    Version int `json:"version"`
    Instance string `json:"instanceId,omitempty"`
    Principal string `json:"principal"`
    Session string `json:"session"`
    ProjectID string `json:"projectId,omitempty"`
    Profile string `json:"profile"`
    Type string `json:"type"`
    State string `json:"state"`
    NativeID string `json:"nativeId,omitempty"`
}
func absolute(path string)bool{return filepath.IsAbs(path)&&filepath.Clean(path)==path&&!strings.ContainsRune(path,0)}
func New(state *store.Store,sessions *session.Repository,p Profile,create Creator)(*Native,error){
    if state==nil||sessions==nil||Lookup(p.Type).CreatesSession()&&create==nil{return nil,ErrProfile}
    fingerprint,err:=ProfileFingerprint(p);if err!=nil{return nil,err};p.Environment=append([]string{},p.Environment...)
    return &Native{state:state,sessions:sessions,profile:p,fingerprint:fingerprint,create:create},nil
}
// ProfileFingerprint is shared with the offline converter; it hashes only fixed
// executable/storage bindings and never provider credential environment values.
func ProfileFingerprint(p Profile)(string,error){
    if !absolute(p.Executable)||!absolute(p.DataRoot)||p.Environment==nil{return "",ErrProfile}
    if !Lookup(p.Type).System(){return "",ErrProfile}
    if Lookup(p.Type).UsesBridge()&&(!absolute(p.PiEntry)||!absolute(p.Bridge)){return "",ErrProfile}
    if !Lookup(p.Type).UsesBridge()&&(p.PiEntry!=""||p.Bridge!=""){return "",ErrProfile}
    seen:=map[string]bool{};storage:=map[string]string{}
    for _,entry:=range p.Environment{
        key,value,ok:=strings.Cut(entry,"=");if !ok||key==""||strings.ContainsRune(entry,0)||seen[key]{return "",ErrProfile};seen[key]=true
        switch key{case "HOME","XDG_DATA_HOME","XDG_CONFIG_HOME","PI_CODING_AGENT_DIR","CODEX_HOME":if !absolute(value){return "",ErrProfile};storage[key]=value}
        // Control-plane injection is never a provider environment setting.
        if strings.HasPrefix(key,"AGENUX_")||key=="LD_PRELOAD"||strings.HasPrefix(key,"DYLD_"){return "",ErrProfile}
    }
    if d:=Lookup(p.Type);d.ConfigKey!=""&&storage[d.ConfigKey]==""{return "",ErrProfile}
    p.Environment=append([]string{},p.Environment...)
    // Environment values can contain provider credentials; do not persist them
    // or a reusable hash of them in binding metadata.
    pin:=struct{Type,Executable,PiEntry,Bridge,DataRoot string;Storage map[string]string}{p.Type,p.Executable,p.PiEntry,p.Bridge,p.DataRoot,storage}
    data,_:=json.Marshal(pin);sum:=sha256.Sum256(data)
    return hex.EncodeToString(sum[:]),nil
}
func (n *Native) Plan(ctx context.Context,owner identity.Principal,sid string)(Plan,error){
    if ctx==nil{return Plan{},ErrProfile};if err:=ctx.Err();err!=nil{return Plan{},err}
    row,lookupErr:=n.sessions.Usable(owner,sid);if lookupErr!=nil{return Plan{},lookupErr}
    // External-service bindings must never fall through to managed creation.
    if err:=n.state.Update(func(tx *store.Tx)error{_,err:=tx.Read("external-"+sid+".json",4096,0600);if os.IsNotExist(err){return nil};if err!=nil{return err};return errors.New("EXTERNAL_ADAPTER_REQUIRED")});err!=nil{return Plan{},err}
    p:=n.profile;dir:=filepath.Join(p.DataRoot,owner.ID,sid)
    cwd:=dir;if row.ProjectID!=""{cwd=filepath.Join(p.DataRoot,owner.ID,"projects",row.ProjectID)}
    result:=Plan{Principal:owner.ID,Session:sid,ProjectID:row.ProjectID,Executable:p.Executable,Directory:cwd,Environment:append([]string{},p.Environment...)}
    file:="native-"+sid+".json"
    record:=binding{Version:1,Principal:owner.ID,Session:sid,ProjectID:row.ProjectID,Profile:n.fingerprint,Type:p.Type,State:"pending"}
    def:=Lookup(p.Type)
    if def.Protocol()==ThreadProtocol||def.TerminalOnly(){record.Instance=n.sessions.InstanceID()}
    fresh:=false
    err:=n.state.Update(func(tx *store.Tx)error{
        raw,err:=tx.Read(file,4096,0600)
        if os.IsNotExist(err){fresh=true;data,_:=json.Marshal(record);return tx.Write(file,data)}
        if err!=nil{return err}
        var saved binding;if json.Unmarshal(raw,&saved)!=nil||saved.Version!=1||saved.Principal!=owner.ID||saved.Session!=sid||saved.ProjectID!=row.ProjectID||saved.Profile!=n.fingerprint||saved.Type!=p.Type||saved.Instance!=record.Instance{return ErrBinding}
        if saved.State!="ready"{return ErrUncertain}
        if !def.ValidID(saved.NativeID){return ErrNative}
        record=saved;return nil
    });if err!=nil{return Plan{},err}
    if fresh{
        id:="pi.jsonl"
        if def.TerminalOnly(){id=sid}
        if def.CreatesSession(){
            id,err=n.create(ctx,result)
            if err!=nil{return Plan{},ErrUncertain}
            if !def.ValidID(id){return Plan{},ErrNative}
        }
        pendingRecord:=record;record.NativeID=id;record.State="ready"
        err=n.state.Update(func(tx *store.Tx)error{
            raw,err:=tx.Read(file,4096,0600);if err!=nil{return err}
            var pending binding;if json.Unmarshal(raw,&pending)!=nil||pending!=pendingRecord{return ErrBinding}
            data,_:=json.Marshal(record);return tx.Write(file,data)
        });if err!=nil{return Plan{},err}
    }
    // A concurrent delete must not turn a completed native creation into a new
    // launch. Preserve its binding for explicit reconciliation instead.
    if _,err=n.sessions.Usable(owner,sid);err!=nil{return Plan{},err}
    if err=ctx.Err();err!=nil{return Plan{},err}
    result.NativeID=record.NativeID
    result.Args,err=def.Arguments(p,owner.ID,sid,record.NativeID)
    return result,err
}

// Installed skills are execution-owned; the fixed directory is never supplied by RPC.
func InstalledSkillArgs(p Profile)[]string{for _,entry:=range p.Environment{if strings.HasPrefix(entry,"HOME="){return []string{"--skill",filepath.Join(strings.TrimPrefix(entry,"HOME="),"installed-skills")}}};return nil}

// ExistingPlan reads a ready binding without creating sessions or mutating state.
// Archived sessions remain readable, while deleted/foreign sessions are fenced.
func(n *Native)ExistingPlan(ctx context.Context,owner identity.Principal,sid string)(Plan,error){
    if ctx==nil{return Plan{},ErrProfile};if err:=ctx.Err();err!=nil{return Plan{},err};row,err:=n.sessions.Find(owner,sid);if err!=nil{return Plan{},err}
    var saved binding
    err=n.state.Update(func(tx *store.Tx)error{
        if _,e:=tx.Read("external-"+sid+".json",4096,0600);!os.IsNotExist(e){if e!=nil{return e};return errors.New("EXTERNAL_ADAPTER_REQUIRED")}
        raw,e:=tx.Read("native-"+sid+".json",4096,0600);if e!=nil{return e}
        if json.Unmarshal(raw,&saved)!=nil||saved.Version!=1||saved.Principal!=owner.ID||saved.Session!=sid||saved.ProjectID!=row.ProjectID||saved.Profile!=n.fingerprint||saved.Type!=n.profile.Type{return ErrBinding}
        if saved.State!="ready"{return ErrUncertain};if saved.Type!="opencode"||!nativeID.MatchString(saved.NativeID){return ErrNative};return nil
    });if err!=nil{return Plan{},err}
    p:=n.profile;cwd:=filepath.Join(p.DataRoot,owner.ID,sid);if row.ProjectID!=""{cwd=filepath.Join(p.DataRoot,owner.ID,"projects",row.ProjectID)}
    return Plan{Principal:owner.ID,Session:sid,ProjectID:row.ProjectID,Executable:p.Executable,Directory:cwd,Environment:append([]string{},p.Environment...),NativeID:saved.NativeID,Args:[]string{"--session",saved.NativeID}},nil
}
