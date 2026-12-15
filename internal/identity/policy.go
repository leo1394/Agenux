package identity

import (
    "crypto/sha256"
    "encoding/base64"
    "encoding/json"
    "slices"
    "errors"
    "strings"
    "time"
)

// Authentication stays transport-specific. The resulting authority is never
// decoded from a request and never contains a bearer token or an OS password.
type Realm uint8
const (
    Personal Realm = iota+1
    Delegated
    Consumer
)

type Action string
const (
    OpenSession Action = "session:create"
    ReadSession Action = "session:read"
    SendText Action = "chat:send"
    UploadAttachment Action = "attachment:upload"
    ReadAttachment Action = "attachment:read"
    DeleteAttachment Action = "attachment:delete"
    DiscoverTools Action = "mcp:discover"
    InvokeTools Action = "mcp:invoke"
    NativeAccess Action = "native"
    CallClientTool Action = "client-tool"
    ManageGrants Action = "grants"
    ExecuteGrant Action = "delegated"
)

type Resource struct{
    Realm Realm
    Instance,Owner,Grant string
}
type Subject struct{
    target Resource
    issuer,tenant,app string
    client,thumb string
    authenticated int64
    nativeGrant bool
    anonymous bool
    scopes string
    expires time.Time
}

func PersonalSubject(instance string,p Principal)Subject{
    if !ValidPrincipalID(instance)||!ValidPrincipalID(p.ID)||p.Username==""{return Subject{}}
    return Subject{target:Resource{Realm:Personal,Instance:instance,Owner:p.ID}}
}

// Called only after the ledger verifies the grant proof, binding and revocation.
func DelegatedSubject(instance string,p Principal,grant string,expires time.Time)Subject{
    s:=PersonalSubject(instance,p)
    if s.target.Realm!=Personal||!ValidPrincipalID(grant)||expires.IsZero(){return Subject{}}
    s.target.Realm=Delegated;s.target.Grant=grant;s.expires=expires
    return s
}

// NativeDelegation is constructed only after the ledger authenticates a
// native grant. A fixed report grant retains ExecuteGrant alone.
func NativeDelegation(instance string,p Principal,grant string,expires time.Time)Subject{
    s:=DelegatedSubject(instance,p,grant,expires)
    if s.target.Realm!=Delegated{return Subject{}}
    s.nativeGrant=true
    return s
}

// Preserve existing HTTPS directories exactly. OAuth subjects never acquire
// a UID, even when sub equals a login name or a system principal UUID.
func ConsumerSubject(issuer,tenant,app,sub,audience,scopes string,expires time.Time)Subject{
    if issuer==""||tenant==""||app==""||sub==""||audience==""||expires.IsZero(){return Subject{}}
    raw,_:=json.Marshal([]string{"consumer",issuer,tenant,app,sub,audience})
    sum:=sha256.Sum256(raw)
    owner:=base64.RawURLEncoding.EncodeToString(sum[:])
    return Subject{target:Resource{Realm:Consumer,Instance:audience,Owner:owner},issuer:issuer,tenant:tenant,app:app,scopes:scopes,expires:expires}
}
// WithClaimProof binds the verified grant metadata used for an explicit
// transfer. Missing role information never authorizes either side.
func(s Subject)WithClaimProof(client,thumb string,anonymous *bool,authenticated int64)Subject{
    if s.target.Realm!=Consumer||anonymous==nil||client==""||thumb==""{return s}
    s.client,s.thumb,s.anonymous,s.authenticated=client,thumb,*anonymous,authenticated
    return s
}

func(s Subject)CanClaim(from Subject,now time.Time)bool{
    age:=now.Unix()-s.authenticated
    return s.sameApplication(from)&&s.target.Owner!=from.target.Owner&&s.client!=""&&s.client==from.client&&
        s.thumb!=""&&s.thumb==from.thumb&&!s.anonymous&&from.anonymous&&s.authenticated>0&&age>=0&&age<300&&
        s.Allows(s.target,OpenSession,now)&&s.Allows(s.target,ReadSession,now)&&
        from.Allows(from.target,ReadSession,now)&&from.Allows(from.target,SendText,now)
}

func(s Subject)sameApplication(other Subject)bool{
    return s.target.Realm==Consumer&&other.target.Realm==Consumer&&s.issuer==other.issuer&&
        s.tenant==other.tenant&&s.app==other.app&&s.target.Instance==other.target.Instance
}
func(s Subject)ConsumerPartition()(string,string){return s.tenant,s.app}
func(s Subject)Resource()Resource{return s.target}
func(s Subject)Allows(target Resource,action Action,now time.Time)bool{
    if target!=s.target||target.Instance==""||target.Owner==""||!s.expires.IsZero()&&!now.Before(s.expires){return false}
    switch target.Realm{
    case Personal:
        return action==NativeAccess||action==CallClientTool||action==ManageGrants||action==OpenSession||action==ReadSession
    case Delegated:
        if s.nativeGrant{return target.Grant!=""&&(action==NativeAccess||action==CallClientTool||action==OpenSession||action==ReadSession)}
        return action==ExecuteGrant&&target.Grant!=""
    case Consumer:
        if action!=DiscoverTools&&action!=InvokeTools&&action!=OpenSession&&action!=ReadSession&&action!=SendText&&action!=UploadAttachment&&action!=ReadAttachment&&action!=DeleteAttachment{return false}
        return slices.Contains(strings.Fields(s.scopes),string(action))
    }
    return false
}

// Policy is built from trusted instance capabilities or the configured task
// profile. Callers cannot promote a consumer token to a native capability.
type Policy struct{
    Realm Realm
    Instance string
    Tasks,ClientTools bool
}

var ErrUnsupported=errors.New("METHOD_NOT_SUPPORTED")

func(p Policy)Authorize(s Subject,target Resource,action Action,now time.Time)error{
    if p.Realm!=target.Realm||p.Instance!=target.Instance||!s.Allows(target,action,now){return ErrRevoked}
    if target.Realm==Delegated&&!p.Tasks{return ErrUnsupported}
    switch action{
    case ManageGrants,ExecuteGrant:
        if !p.Tasks{return ErrUnsupported}
    case CallClientTool:
        if !p.ClientTools{return ErrUnsupported}
    }
    return nil
}
