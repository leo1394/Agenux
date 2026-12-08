package adapter

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "agenux-cli/internal/store"
    "context"
    "crypto/sha256"
    "crypto/hmac"
    "crypto/rand"
    "encoding/hex"
    "encoding/json"
    "os"
    "strconv"
    "strings"
    "sync"
    "time"
)
type ImportOperation func(context.Context,HistorySource,bool)(string,error)
type ImportCandidate struct{CandidateID string `json:"candidateId"`;Type string `json:"type"`;SourceID string `json:"sourceId"`;State string `json:"state"`;Importable bool `json:"importable"`;Reason string `json:"reason,omitempty"`}
type ImportResult struct{SessionID string `json:"sessionId"`;Reused bool `json:"reused"`}
type ImportRecord struct{Version int `json:"version"`;Principal string `json:"principal"`;Instance string `json:"instance"`;Session string `json:"session"`;SourceKey string `json:"sourceKey"`;SourceDigest string `json:"sourceDigest"`;Type string `json:"type"`;State string `json:"state"`;NativeID string `json:"nativeId,omitempty"`}
type Imports struct{key []byte;mu sync.Mutex;state *store.Store;sessions *session.Repository;instance,kind string;sources []HistorySource;profiles map[string]Profile;operate ImportOperation;now func()time.Time}
func NewImports(state *store.Store,sessions *session.Repository,instance,kind string,sources []HistorySource,profiles map[string]Profile,operate ImportOperation)(*Imports,error){
    if state==nil||sessions==nil||!identity.ValidPrincipalID(instance)||operate==nil||len(sources)>128{return nil,ErrHistoryConfig};ids:=map[string]bool{};for _,source:=range sources{if ValidateHistorySource(source)!=nil||source.Instance!=instance||source.Type!=kind||ids[source.ID]||profiles[source.Principal].Type!=kind{return nil,ErrHistoryConfig};ids[source.ID]=true};var key []byte;err:=state.Update(func(tx *store.Tx)error{var e error;key,e=tx.Read("history-candidate.key",32,0600);if os.IsNotExist(e){key=make([]byte,32);if _,e=rand.Read(key);e!=nil{return e};return tx.Write("history-candidate.key",key)};if e!=nil{return e};if len(key)!=32{return ErrHistoryConfig};return nil});if err!=nil{return nil,err};return &Imports{key:key,state:state,sessions:sessions,instance:instance,kind:kind,sources:append([]HistorySource{},sources...),profiles:profiles,operate:operate,now:time.Now},nil
}
func (i *Imports)candidateToken(source HistorySource,issued int64)string{data,_:=json.Marshal(struct{Source HistorySource;Issued int64}{source,issued});mac:=hmac.New(sha256.New,i.key);mac.Write(data);return strconv.FormatInt(issued,10)+"."+hex.EncodeToString(mac.Sum(nil))}
func (i *Imports)Discover(ctx context.Context,owner identity.Principal)([]ImportCandidate,error){
    rows:=[]ImportCandidate{};issued:=i.now().UnixMilli();for _,source:=range i.sources{if source.Principal!=owner.ID{continue};_,err:=i.operate(ctx,source,false);row:=ImportCandidate{CandidateID:i.candidateToken(source,issued),Type:source.Type,SourceID:source.ID,State:"snapshot",Importable:err==nil};if err!=nil{row.State="unavailable";row.Reason=ImportError(err).Error()};rows=append(rows,row)};return rows,nil
}
func ImportError(err error)error{if err==nil{return nil};for _,known:=range []error{ErrHistoryConfig,ErrHistorySource,ErrHistoryBusy,ErrImportUnsupported,ErrImportFailed,ErrImportDeleted,ErrImportConflict}{if err.Error()==known.Error(){return known}};return ErrImportFailed}
func(i *Imports)Import(ctx context.Context,owner identity.Principal,token string)(ImportResult,error){
    i.mu.Lock();defer i.mu.Unlock();empty:=ImportResult{};parts:=strings.Split(token,".");if len(parts)!=2||len(parts[0])!=13||!historyDigest.MatchString(parts[1]){return empty,session.ErrNotFound};issued,e:=strconv.ParseInt(parts[0],10,64);now:=i.now().UnixMilli();if e!=nil||issued>now||now-issued>300000{return empty,session.ErrNotFound}
    var source HistorySource;found:=false;for _,s:=range i.sources{if s.Principal==owner.ID&&hmac.Equal([]byte(i.candidateToken(s,issued)),[]byte(token)){source=s;found=true;break}};if !found{return empty,session.ErrNotFound};if _,e=i.operate(ctx,source,false);e!=nil{return empty,ImportError(e)}
    sid:=HistorySessionID(source);exists,deleted,e:=i.sessions.ImportState(owner,sid);if e!=nil{return empty,e};if deleted{return empty,ErrImportDeleted}
    file:="import-"+sid+".json";record:=ImportRecord{Version:1,Principal:owner.ID,Instance:i.instance,Session:sid,SourceKey:HistorySourceKey(source),SourceDigest:source.SHA256,Type:source.Type,State:"pending"}
    e=i.state.Update(func(tx *store.Tx)error{raw,e:=tx.Read(file,4096,0600);if os.IsNotExist(e){if exists{return ErrImportConflict};data,_:=json.Marshal(record);return tx.Write(file,data)};if e!=nil{return e};var saved ImportRecord;if json.Unmarshal(raw,&saved)!=nil||saved.Version!=1||saved.Principal!=record.Principal||saved.Instance!=record.Instance||saved.Session!=sid||saved.SourceKey!=record.SourceKey||saved.SourceDigest!=record.SourceDigest||saved.Type!=record.Type||(saved.State!="ready"&&saved.State!="pending"){return ErrImportConflict};record=saved;return nil});if e!=nil{return empty,e}
    if exists{if record.State!="ready"{return empty,ErrImportConflict};return ImportResult{sid,true},nil}
    native,e:=i.operate(ctx,source,true);if e!=nil{return empty,ImportError(e)};if source.Type=="pi"&&native!="pi.jsonl"||source.Type=="opencode"&&!nativeID.MatchString(native){return empty,ErrImportFailed}
    profile:=i.profiles[owner.ID];fingerprint,e:=ProfileFingerprint(profile);if e!=nil{return empty,e};record.State="ready";record.NativeID=native
    e=i.sessions.PublishImport(owner,sid,func(tx *store.Tx)error{raw,_:=json.Marshal(binding{Version:1,Principal:owner.ID,Session:sid,Profile:fingerprint,Type:source.Type,State:"ready",NativeID:native});if e:=tx.Write("native-"+sid+".json",raw);e!=nil{return e};raw,_=json.Marshal(record);return tx.Write(file,raw)});if e!=nil{return empty,e};return ImportResult{sid,false},nil
}

func(i *Imports)Recorded(owner identity.Principal,sid string)(bool,error){
    if _,err:=i.sessions.Find(owner,sid);err!=nil{return false,err};found:=false
    err:=i.state.Update(func(tx *store.Tx)error{raw,e:=tx.Read("import-"+sid+".json",4096,0600);if os.IsNotExist(e){return nil};if e!=nil{return e};var record ImportRecord;if json.Unmarshal(raw,&record)!=nil||record.Version!=1||record.Principal!=owner.ID||record.Instance!=i.instance||record.Session!=sid||record.State!="ready"||record.Type!=i.kind{return ErrImportConflict};found=true;return nil});return found,err
}
