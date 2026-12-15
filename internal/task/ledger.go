// Package task owns the candidate task ledger. It never automatically retries a
// working attempt after restart and does not invoke a provider itself.
package task

import (
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/store"
    "bytes"
    "io"
    "crypto/rand"
    "crypto/sha256"
    "crypto/subtle"
    "encoding/base64"
    "encoding/hex"
    "encoding/json"
    "errors"
    "fmt"
    "os"
    "regexp"
    "strings"
    "time"
    "sync"
    "unicode/utf8"
)
var ErrDenied=errors.New("Delegation denied")
var ErrUnavailable=errors.New("Task unavailable")
var ErrRequest=errors.New("Invalid report request")
var ErrConflict=errors.New("Idempotency key conflict")
var ErrLimit=errors.New("Task ledger limit reached")
var ErrState=errors.New("Invalid candidate task state")
var actorID=regexp.MustCompile(`^[-\w.]{1,100}$`)
var profileID=regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
type Grant struct{Native bool `json:"native,omitempty"`;ID,Principal,Actor,Profile,SecretHash string;Expires int64;Slots int;Revoked bool}
type Issued struct{GrantID,Credential,ActorID,PrincipalID,InstanceID,Profile string;ExpiresAt int64;MaxConcurrent int}
type Event struct{Seq uint64;AttemptID,State,Reason string;At int64;Usage json.RawMessage}
type Failure struct{Code,AttemptID,SideEffect,OperatorAction string;Retryable bool;RetryAfter *int}
type Task struct{NativeSession string `json:"nativeSession,omitempty"`;NativeRun string `json:"nativeRun,omitempty"`;ID,GrantID,Principal,Profile,Key,Text,State,AttemptID,Artifact string;Created int64;Failure *Failure;Dispatch *Dispatch;ContextID string;Messages []Message;SubmissionHash string;ResultParts json.RawMessage;ReplyMode string;Usage json.RawMessage;Model string;Events []Event;StatusEvents []Event `json:",omitempty"`}
type document struct{Version int;InstanceID string;NextSeq uint64;Grants []Grant;Tasks []Task;Push []PushRecord}
type Ledger struct{BuildVersion string;state *store.Store;instance string;profiles map[string]bool;native map[string]bool;requireInput map[string]bool;media map[string]map[string]bool;endpoints map[string]string;deliverMu sync.Mutex;now func()time.Time}
type Profile struct{Name string;Native bool;RequireInput bool;InputMedia []string}
func New(state *store.Store,instance string,profiles []string)(*Ledger,error){
    fixed:=make([]Profile,len(profiles));for i,name:=range profiles{fixed[i]=Profile{Name:name}};return NewWithProfiles(state,instance,fixed)
}
// Profiles are fixed by deployment, never supplied by a delegated request.
func NewWithProfiles(state *store.Store,instance string,profiles []Profile)(*Ledger,error){return NewConfigured(state,instance,profiles,nil)}
func NewConfigured(state *store.Store,instance string,profiles []Profile,endpoints map[string]string)(*Ledger,error){
    if state==nil||!identity.ValidPrincipalID(instance)||len(profiles)==0||len(profiles)>64{return nil,ErrState}
    l:=&Ledger{BuildVersion:"dev",state:state,instance:instance,profiles:map[string]bool{},native:map[string]bool{},requireInput:map[string]bool{},media:map[string]map[string]bool{},now:time.Now}
    for _,profile:=range profiles{name:=profile.Name;if !profileID.MatchString(name)||l.profiles[name]{return nil,ErrState};if profile.Native&&(profile.RequireInput||len(profile.InputMedia)>0){return nil,ErrState};l.native[name]=profile.Native;l.profiles[name]=true;l.requireInput[name]=profile.RequireInput;l.media[name]=map[string]bool{};for _,kind:=range profile.InputMedia{if !attachment.TaskMedia(kind)||l.media[name][kind]{return nil,ErrState};l.media[name][kind]=true}}
    l.endpoints=map[string]string{};if len(endpoints)>64{return nil,ErrState};for url,key:=range endpoints{if !validPushURL(url)||len(key)<32||len(key)>4096{return nil,ErrState};l.endpoints[url]=key}
    err:=state.Update(func(tx *store.Tx)error{_,err:=l.load(tx);return err});return l,err
}
func uuid()(string,error){var b [16]byte;if _,err:=rand.Read(b[:]);err!=nil{return "",err};b[6]=b[6]&15|64;b[8]=b[8]&63|128;return fmt.Sprintf("%x-%x-%x-%x-%x",b[:4],b[4:6],b[6:8],b[8:10],b[10:]),nil}
func digest(value string)string{sum:=sha256.Sum256([]byte(value));return hex.EncodeToString(sum[:])}
func validOwner(p identity.Principal)bool{return identity.ValidPrincipalID(p.ID)&&p.Username!=""}
func (l *Ledger) load(tx *store.Tx)(document,error){
    data,err:=tx.Read("go-tasks.json",1048576,0600);if os.IsNotExist(err){return document{Version:1,InstanceID:l.instance,Grants:[]Grant{},Tasks:[]Task{}},nil};if err!=nil{return document{},err}
    return l.decode(data)
}
func (l *Ledger) decode(data []byte)(document,error){
    var d document;decoder:=json.NewDecoder(bytes.NewReader(data));decoder.DisallowUnknownFields();if decoder.Decode(&d)!=nil||decoder.Decode(new(any))!=io.EOF||(d.Version!=1&&d.Version!=2)||d.InstanceID!=l.instance||len(d.Grants)>128||len(d.Tasks)>512||d.NextSeq>4503599627370495{return d,ErrState}
    grants:=map[string]Grant{};ids:=map[string]bool{};sequences:=map[uint64]bool{};keys:=map[string]bool{};statusSequences:=map[uint64]bool{}
    for _,g:=range d.Grants{hash,err:=hex.DecodeString(g.SecretHash);if !identity.ValidPrincipalID(g.ID)||!identity.ValidPrincipalID(g.Principal)||!actorID.MatchString(g.Actor)||!l.profiles[g.Profile]||err!=nil||len(hash)!=32||g.Slots<1||g.Slots>8||g.Expires<=0||grants[g.ID].ID!=""{return d,ErrState};grants[g.ID]=g}
    for _,t:=range d.Tasks{
        g:=grants[t.GrantID];if !identity.ValidPrincipalID(t.ID)||ids[t.ID]||g.ID==""||!l.validBinding(g,t)||g.Principal!=t.Principal||g.Profile!=t.Profile||utf16Length(t.Text)>65536||len(t.Events)==0||len(t.Events)>128{return d,ErrState};ids[t.ID]=true
        for _,message:=range t.Messages{raw,_:=json.Marshal(message);if _,_,_,err:=parseMessage(raw,l.media[t.Profile]);err!=nil{return d,ErrState}}
        key:=t.GrantID+":"+t.Key;if keys[key]||!validTask(t){return d,ErrState};keys[key]=true
        switch t.State{case "queued","working","completed","failed","canceled","auth","input":default:return d,ErrState}
        if t.State=="working"&&!identity.ValidPrincipalID(t.AttemptID){return d,ErrState}
        var last uint64;for _,e:=range t.Events{if e.Seq<=last||e.Seq>d.NextSeq||sequences[e.Seq]{return d,ErrState};last=e.Seq;sequences[e.Seq]=true}
        if t.Events[len(t.Events)-1].State!=t.State{return d,ErrState}
        if len(t.StatusEvents)>0{
            if d.Version<2||len(t.StatusEvents)>128||t.StatusEvents[0].State!="queued"||t.StatusEvents[len(t.StatusEvents)-1].State!=t.State{return d,ErrState}
            transitions:=[]string{};for _,event:=range t.Events{if len(transitions)==0||transitions[len(transitions)-1]!=event.State{transitions=append(transitions,event.State)}}
            if len(transitions)!=len(t.StatusEvents){return d,ErrState};for i,event:=range t.StatusEvents{if event.State!=transitions[i]{return d,ErrState}}
            var sequence uint64;var at int64
            for i,e:=range t.StatusEvents{if e.Seq<=sequence||e.Seq>d.NextSeq||statusSequences[e.Seq]||e.At<at||wireStates[e.State]==""||i>0&&e.State==t.StatusEvents[i-1].State{return d,ErrState};sequence=e.Seq;at=e.At;statusSequences[e.Seq]=true}
        }
    }
    if !validPushRecords(d){return d,ErrState}
    return d,nil
}
func save(tx *store.Tx,d document)error{d.Version=2;data,err:=json.Marshal(d);if err!=nil{return err};if len(data)>1048576{return ErrLimit};return tx.Write("go-tasks.json",data)}
func (l *Ledger) change(fn func(*document)error)error{return l.state.Update(func(tx *store.Tx)error{d,err:=l.load(tx);if err!=nil{return err};if err=fn(&d);err!=nil{return err};return save(tx,d)})}
func (l *Ledger) Create(p identity.Principal,actor,profile string,ttl,slots int)(Issued,error){
    if !validOwner(p)||!actorID.MatchString(actor)||!l.profiles[profile]||ttl<1||ttl>86400||slots<1||slots>8{return Issued{},ErrRequest}
    id,err:=uuid();if err!=nil{return Issued{},err};var random [32]byte;if _,err=rand.Read(random[:]);err!=nil{return Issued{},err}
    credential:=base64.RawURLEncoding.EncodeToString(random[:]);expires:=l.now().UnixMilli()+int64(ttl)*1000
    g:=Grant{Native:l.native[profile],ID:id,Principal:p.ID,Actor:actor,Profile:profile,SecretHash:digest(credential),Expires:expires,Slots:slots}
    err=l.change(func(d *document)error{if len(d.Grants)>=128{return ErrLimit};d.Grants=append(d.Grants,g);return nil})
    if err!=nil{return Issued{},err};return Issued{id,credential,actor,p.ID,l.instance,profile,expires,slots},nil
}
func (l *Ledger) authorize(d *document,p identity.Principal,id,credential string)(Grant,error){
    if !validOwner(p)||len(credential)>128{return Grant{},ErrDenied}
    hash:=digest(credential)
    for _,g:=range d.Grants{
        if g.ID!=id||g.Native!=l.native[g.Profile]||g.Revoked||subtle.ConstantTimeCompare([]byte(hash),[]byte(g.SecretHash))!=1{continue}
        subject:=identity.DelegatedSubject(l.instance,p,id,time.UnixMilli(g.Expires))
        target:=identity.Resource{Realm:identity.Delegated,Instance:l.instance,Owner:g.Principal,Grant:g.ID}
        policy:=identity.Policy{Realm:identity.Delegated,Instance:l.instance,Tasks:l.profiles[g.Profile]}
        if policy.Authorize(subject,target,identity.ExecuteGrant,l.now())==nil{return g,nil}
    }
    return Grant{},ErrDenied
}
func (l *Ledger) event(d *document,t *Task,state,reason string)error{
    if len(t.Events)>=128||d.NextSeq>=4503599627370495{return ErrLimit};previous:=t.State;d.NextSeq++;t.State=state;at:=l.now().UnixMilli();if at<t.Created{at=t.Created};if n:=len(t.Events);n>0&&at<t.Events[n-1].At{at=t.Events[n-1].At};eventAttempt:=t.AttemptID;if state=="queued"{eventAttempt=""};t.Events=append(t.Events,Event{d.NextSeq,eventAttempt,state,reason,at,append(json.RawMessage(nil),t.Usage...)});if len(t.StatusEvents)>0&&previous!=state{t.StatusEvents=append(t.StatusEvents,Event{Seq:d.NextSeq,State:state,At:at})};return nil
}
func reason(code,attempt,sideEffect string)*Failure{
    action:="inspect_attempt";retry:=false
    switch code{case "PROVIDER_AUTH_REQUIRED":action="login_on_host";case "RATE_LIMITED","PROVIDER_UNAVAILABLE":action="wait";retry=sideEffect=="none";case "UNSUPPORTED_INPUT":action="change_input";case "WORKER_INTERRUPTED":case "GRANT_REVOKED","GRANT_EXPIRED":action="request_delegation";default:code="UNKNOWN"}
    return &Failure{Code:code,AttemptID:attempt,SideEffect:sideEffect,OperatorAction:action,Retryable:retry}
}
func (l *Ledger) cancelGrant(d *document,gid,code string)error{
    for i:=range d.Tasks{t:=&d.Tasks[i];if t.GrantID==gid&&(t.State=="queued"||t.State=="working"||t.State=="auth"||t.State=="input"){
        effect:="none";if t.State=="working"{effect="unknown"};t.Failure=reason(code,t.AttemptID,effect);if err:=l.event(d,t,"canceled",code);err!=nil{return err}
    }};return nil
}
func (l *Ledger) Revoke(p identity.Principal,gid string)error{
    if !validOwner(p){return ErrDenied}
    return l.change(func(d *document)error{for i:=range d.Grants{g:=&d.Grants[i];if g.ID==gid&&g.Principal==p.ID{g.Revoked=true;return l.cancelGrant(d,gid,"GRANT_REVOKED")}};return ErrDenied})
}
func (l *Ledger) Submit(p identity.Principal,gid,credential,profile,key,text string)(Task,error){return l.SubmitWithDispatch(p,gid,credential,profile,key,text,nil)}
func (l *Ledger) SubmitWithDispatch(p identity.Principal,gid,credential,profile,key,text string,raw json.RawMessage)(Task,error){
    dispatch,err:=ParseDispatch(raw);if err!=nil{return Task{},err}
    if key==""||utf16Length(key)>200||!utf8.ValidString(key)||strings.TrimSpace(text)==""||utf16Length(text)>65536||!utf8.ValidString(text){return Task{},ErrRequest}
    var result Task
    err=l.change(func(d *document)error{
        g,err:=l.authorize(d,p,gid,credential);if err!=nil{return err};if g.Native||profile!=g.Profile{return ErrRequest}
        for _,t:=range d.Tasks{if t.GrantID==gid&&t.Key==key{if t.SubmissionHash!=digest(text)||dispatch!=nil&&!sameDispatch(t.Dispatch,dispatch){return ErrConflict};result=t;return nil}}
        if len(d.Tasks)>=512{return ErrLimit};id,err:=uuid();if err!=nil{return err};result=Task{ID:id,GrantID:gid,Principal:p.ID,Profile:profile,Key:key,Text:text,SubmissionHash:digest(text),Dispatch:dispatch,Created:l.now().UnixMilli(),Events:[]Event{}}
        if err=l.event(d,&result,"queued","");err!=nil{return err};d.Tasks=append(d.Tasks,result);return nil
    });return result,err
}
func (l *Ledger) Get(p identity.Principal,id string)(Task,error){
    if !validOwner(p){return Task{},ErrUnavailable};var result Task
    err:=l.state.Update(func(tx *store.Tx)error{d,err:=l.load(tx);if err!=nil{return err};for _,t:=range d.Tasks{if t.ID==id&&t.Principal==p.ID{result=t;return nil}};return ErrUnavailable});return result,err
}
// Claim is an internal worker operation. The worker must use only the selected
// fixed profile; text is task input, never executable/argv configuration.
func (l *Ledger) Claim()(Task,error){
    var result Task
    err:=l.change(func(d *document)error{
        for _,g:=range d.Grants{if g.Revoked||g.Expires<=l.now().UnixMilli(){code:="GRANT_EXPIRED";if g.Revoked{code="GRANT_REVOKED"};if err:=l.cancelGrant(d,g.ID,code);err!=nil{return err}}}
        active:=0;slots:=map[string]int{};for _,t:=range d.Tasks{if t.State=="working"{active++;slots[t.GrantID]++}}
        if active>=8{return nil}
        for i:=range d.Tasks{t:=&d.Tasks[i];if t.State!="queued"{continue};var g Grant;for _,candidate:=range d.Grants{if candidate.ID==t.GrantID{g=candidate;break}}
            if g.Revoked||g.Expires<=l.now().UnixMilli()||slots[g.ID]>=g.Slots{continue}
            attempt,err:=uuid();if err!=nil{return err};t.AttemptID=attempt;if err=l.event(d,t,"working","");err!=nil{return err};result=*t;return nil
        };return nil
    });return result,err
}
func (l *Ledger) Finish(id,attempt,artifact,code,sideEffect string)error{return l.finish(id,attempt,artifact,nil,"",code,sideEffect)}
func (l *Ledger) finish(id,attempt,artifact string,parts json.RawMessage,replyMode,code,sideEffect string)error{return l.finishWithModel(id,attempt,artifact,parts,replyMode,code,sideEffect,"")}
func (l *Ledger) finishWithModel(id,attempt,artifact string,parts json.RawMessage,replyMode,code,sideEffect,model string)error{
    if len(model)>256||!utf8.ValidString(model){return ErrRequest}
    if !validResult(parts,replyMode){return ErrRequest}
    if len(artifact)>262144||!utf8.ValidString(artifact)||(sideEffect!="none"&&sideEffect!="unknown"){return ErrRequest}
    return l.change(func(d *document)error{
        for i:=range d.Tasks{t:=&d.Tasks[i];if t.ID!=id{continue};if t.State!="working"||t.AttemptID!=attempt{return ErrUnavailable}
            for _,g:=range d.Grants{if g.ID==t.GrantID&&(g.Revoked||g.Expires<=l.now().UnixMilli()){reason:="GRANT_EXPIRED";if g.Revoked{reason="GRANT_REVOKED"};return l.cancelGrant(d,g.ID,reason)}}
            if model!=""{t.Model=model}
            if code==""{t.Artifact=artifact;t.ResultParts=append(json.RawMessage(nil),parts...);t.ReplyMode=replyMode;return l.event(d,t,"completed","")}
            t.Failure=reason(code,attempt,sideEffect);state:="failed";if t.Failure.Code=="PROVIDER_AUTH_REQUIRED"{state="auth"};return l.event(d,t,state,t.Failure.Code)
        };return ErrUnavailable
    })
}
// RecoverInterrupted must be called once before starting any worker. It never
// returns an interrupted task to the queue or automatically repeats side effects.
func (l *Ledger) RecoverInterrupted()error{return l.change(func(d *document)error{for i:=range d.Tasks{t:=&d.Tasks[i];if t.State=="working"{t.Failure=reason("WORKER_INTERRUPTED",t.AttemptID,"unknown");if err:=l.event(d,t,"failed","WORKER_INTERRUPTED");err!=nil{return err}}};return nil})}
