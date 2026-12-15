package session

import (
    "agenux-cli/internal/identity"
    "crypto/rand"
    "encoding/base64"
    "fmt"
    "regexp"
    "time"
)

// A manager is bound to a server-selected instance and a verified subject.
// Native records and text conversations retain separate on-disk formats.
type Manager struct{
    subject identity.Subject
    target identity.Resource
}
var textID=regexp.MustCompile("^[a-zA-Z0-9_-]{32}$")
func Bind(subject identity.Subject,realm identity.Realm,instance string)Manager{
    return Manager{subject,identity.Resource{Realm:realm,Instance:instance,Owner:subject.Resource().Owner,Grant:subject.Resource().Grant}}
}
func(m Manager)CanClaim(from Manager)bool{
    return m.target==m.subject.Resource()&&from.target==from.subject.Resource()&&m.subject.CanClaim(from.subject,time.Now())
}
func(m Manager)Owner()string{return m.target.Owner}
func(m Manager)ConsumerPartition()(string,string){return m.subject.ConsumerPartition()}
func(m Manager)BoundTo(realm identity.Realm,id string)bool{return m.target.Realm==realm&&m.target.Instance==id}
func(m Manager)Allows(owner string,action identity.Action)bool{
    target:=m.target;target.Owner=owner
    return m.subject.Allows(target,action,time.Now())
}
func NewMessageID()(string,error){
    var b [24]byte
    if _,err:=rand.Read(b[:]);err!=nil{return "",err}
    return base64.RawURLEncoding.EncodeToString(b[:]),nil
}
func(m Manager)NewID()(string,error){
    if !m.Allows(m.target.Owner,identity.OpenSession){return "",ErrNotFound}
    if m.target.Realm==identity.Consumer{
        return NewMessageID()
    }
    var b [16]byte
    if _,err:=rand.Read(b[:]);err!=nil{return "",err}
    b[6]=b[6]&15|64;b[8]=b[8]&63|128
    return fmt.Sprintf("%x-%x-%x-%x-%x",b[:4],b[4:6],b[6:8],b[8:10],b[10:]),nil
}
func(m Manager)Resolve(owner,id string,action identity.Action)bool{
    if !m.Allows(owner,action){return false}
    switch m.target.Realm{
    case identity.Personal,identity.Delegated:return identity.ValidPrincipalID(id)
    case identity.Consumer:return textID.MatchString(id)
    }
    return false
}
func(r *Repository)manager(p identity.Principal)Manager{
    return Bind(identity.PersonalSubject(r.instanceID,p),identity.Personal,r.instanceID)
}

func(m Manager)Authorize(policy identity.Policy,owner string,action identity.Action)error{
    target:=m.target;target.Owner=owner
    return policy.Authorize(m.subject,target,action,time.Now())
}
