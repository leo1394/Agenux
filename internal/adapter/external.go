package adapter

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "agenux-cli/internal/store"
    "bytes"
    "context"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "errors"
    "io"
    "net"
    "net/http"
    "net/url"
    "os"
    "strconv"
    "strings"
    "time"
)
var ErrExternalConfig=errors.New("ATTACH_CONFIG_INVALID")
var ErrExternalIdentity=errors.New("EXTERNAL_IDENTITY_MISMATCH")
var ErrExternalAuth=errors.New("EXTERNAL_AUTH_REQUIRED")
var ErrExternalUnavailable=errors.New("EXTERNAL_SERVICE_UNAVAILABLE")
var ErrExternalUnsupported=errors.New("ATTACH_UNSUPPORTED")
type ExternalTarget struct{ID string `json:"id"`;Principal string `json:"principalId"`;Type string `json:"type"`;Endpoint string `json:"endpoint"`;NativeID string `json:"nativeSessionId"`;Directory string `json:"directory"`;Version string `json:"version"`;Executable string `json:"executable"`;CredentialFile string `json:"credentialFile"`}
type ExternalBinding struct{Version int `json:"version"`;Principal string `json:"principal"`;Session string `json:"session"`;TargetID string `json:"targetId"`;BindingID string `json:"bindingId"`;Type string `json:"type"`;Origin string `json:"origin"`;NativeID string `json:"nativeId"`}
func ExternalFingerprint(t ExternalTarget)(string,error){
    if !identity.ValidPrincipalID(t.Principal)||len(t.ID)<1||len(t.ID)>64{return "",ErrExternalConfig};for i,c:=range t.ID{if !(c>='a'&&c<='z'||i>0&&(c>='0'&&c<='9'||c=='-')){return "",ErrExternalConfig}}
    if t.Type!="opencode"{return "",ErrExternalUnsupported}
    u,err:=url.Parse(t.Endpoint);if err!=nil||u.Scheme!="http"||u.Hostname()!="127.0.0.1"||u.User!=nil||u.RawQuery!=""||u.Fragment!=""||(u.Path!=""&&u.Path!="/")||u.RawPath!=""{return "",ErrExternalConfig}
    port,e:=strconv.Atoi(u.Port());if e!=nil||port<1||port>65535||!nativeID.MatchString(t.NativeID)||!absolute(t.Directory)||!absolute(t.Executable)||!absolute(t.CredentialFile)||t.Version==""{return "",ErrExternalConfig}
    origin:="http://127.0.0.1";if port!=80{origin+=":"+strconv.Itoa(port)}
    var data bytes.Buffer;encoder:=json.NewEncoder(&data);encoder.SetEscapeHTML(false);if encoder.Encode([]string{origin,t.NativeID,t.Directory,t.Version,t.Executable})!=nil{return "",ErrExternalConfig};raw:=bytes.TrimSuffix(data.Bytes(),[]byte{'\n'});raw=bytes.ReplaceAll(raw,[]byte(`\u2028`),[]byte("\u2028"));raw=bytes.ReplaceAll(raw,[]byte(`\u2029`),[]byte("\u2029"));sum:=sha256.Sum256(raw);return hex.EncodeToString(sum[:]),nil
}
// ProbeExternal performs GET-only identity checks. Credentials remain broker-side.
func ProbeExternal(ctx context.Context,t ExternalTarget,expected,username,password string)error{
    hash,err:=ExternalFingerprint(t);if err!=nil{return err};if expected!=""&&hash!=expected{return ErrExternalIdentity}
    if username==""||password==""||strings.ContainsAny(username,":\r\n")||strings.ContainsAny(password,"\r\n"){return ErrExternalConfig}
    ctx,cancel:=context.WithTimeout(ctx,12*time.Second);defer cancel()
    transport:=&http.Transport{Proxy:nil,DisableKeepAlives:true,DialContext:(&net.Dialer{Timeout:3*time.Second}).DialContext,MaxResponseHeaderBytes:16384,ResponseHeaderTimeout:4*time.Second};defer transport.CloseIdleConnections()
    client:=&http.Client{Transport:transport,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
    base,_:=url.Parse(t.Endpoint)
    request:=func(path string,auth bool)(int,[]byte,error){u:=*base;parsed,_:=url.Parse(path);u.Path=parsed.Path;u.RawQuery=parsed.RawQuery;req,err:=http.NewRequestWithContext(ctx,"GET",u.String(),nil);if err!=nil{return 0,nil,ErrExternalConfig};if auth{req.SetBasicAuth(username,password)};response,err:=client.Do(req);if err!=nil{return 0,nil,ErrExternalUnavailable};defer response.Body.Close();body,err:=io.ReadAll(io.LimitReader(response.Body,65537));if err!=nil||len(body)>65536{return 0,nil,ErrExternalIdentity};return response.StatusCode,body,nil}
    status,_,err:=request("/global/health",false);if err!=nil{return err};if status!=401{return ErrExternalAuth}
    status,body,err:=request("/global/health",true);if err!=nil{return err};var health struct{Healthy bool;Version string};if status!=200||json.Unmarshal(body,&health)!=nil||!health.Healthy||health.Version!=t.Version{return ErrExternalIdentity}
    status,body,err=request("/session/"+url.PathEscape(t.NativeID)+"?directory="+url.QueryEscape(t.Directory),true);if err!=nil{return err};var record struct{ID,Directory string};if status!=200||json.Unmarshal(body,&record)!=nil||record.ID!=t.NativeID||record.Directory!=t.Directory{return ErrExternalIdentity};return nil
}
type ExternalProbe func(context.Context,string,string,string)error
type External struct{state *store.Store;sessions *session.Repository;targets map[string]ExternalTarget;probe ExternalProbe}
func NewExternal(state *store.Store,sessions *session.Repository,targets []ExternalTarget,probe ExternalProbe)(*External,error){
    if state==nil||sessions==nil||probe==nil||len(targets)>128{return nil,ErrExternalConfig};result:=&External{state,sessions,map[string]ExternalTarget{},probe}
    for _,target:=range targets{if _,err:=ExternalFingerprint(target);err!=nil{return nil,err};key:=target.Principal+":"+target.ID;if _,ok:=result.targets[key];ok{return nil,ErrExternalConfig};result.targets[key]=target};return result,nil
}
func(e *External)List(owner identity.Principal)[]map[string]string{rows:=[]map[string]string{};for _,t:=range e.targets{if t.Principal==owner.ID{rows=append(rows,map[string]string{"id":t.ID,"type":t.Type,"mode":"service"})}};return rows}
func(e *External)Attach(ctx context.Context,owner identity.Principal,target string)(string,error){
    t,ok:=e.targets[owner.ID+":"+target];if !ok{return "",session.ErrNotFound};hash,_:=ExternalFingerprint(t);if err:=e.probe(ctx,owner.ID,t.ID,hash);err!=nil{return "",err}
    return e.sessions.OpenPrepared(owner,func(tx *store.Tx,sid string)error{b:=ExternalBinding{1,owner.ID,sid,t.ID,hash,t.Type,"external-service",t.NativeID};raw,err:=json.Marshal(b);if err!=nil{return err};return tx.Write("external-"+sid+".json",raw)})
}
func(e *External)Recorded(owner identity.Principal,sid string)(ExternalBinding,bool,error){
    var result ExternalBinding;if _,err:=e.sessions.Find(owner,sid);err!=nil{return result,false,err}
    err:=e.state.Update(func(tx *store.Tx)error{raw,err:=tx.Read("external-"+sid+".json",4096,0600);if err!=nil{return err};decoder:=json.NewDecoder(bytes.NewReader(raw));decoder.DisallowUnknownFields();if decoder.Decode(&result)!=nil||decoder.Decode(new(any))!=io.EOF{return ErrExternalIdentity};return nil})
    if os.IsNotExist(err){return result,false,nil}
    if errors.Is(err,io.EOF){return result,false,ErrExternalIdentity};if err!=nil{return result,false,err}
    if result.Version!=1||result.Principal!=owner.ID||result.Session!=sid||result.Type!="opencode"||result.Origin!="external-service"||!nativeID.MatchString(result.NativeID){return result,true,ErrExternalIdentity};return result,true,nil
}
func(e *External)Binding(owner identity.Principal,sid string)(ExternalBinding,bool,error){
    result,found,err:=e.Recorded(owner,sid);if err!=nil||!found{return result,found,err}
    t,ok:=e.targets[owner.ID+":"+result.TargetID];if !ok{return result,true,ErrExternalIdentity};hash,err:=ExternalFingerprint(t)
    if err!=nil||result.Version!=1||result.Principal!=owner.ID||result.Session!=sid||result.BindingID!=hash||result.NativeID!=t.NativeID||result.Type!="opencode"||result.Origin!="external-service"{return result,true,ErrExternalIdentity};return result,true,nil
}
