package deployment

import (
    "agenux-cli/internal/identity"
    "errors"
    "regexp"
    "sort"
)

type Account struct{UID uint32;Name,Identity string}
type AccessState struct{LegacyPrincipalID string `json:"legacyPrincipalId"`;Principals []identity.Principal `json:"principals"`}
type AccessPlan struct{State AccessState;Identities map[string]string;Allowed []Account}
var accountName=regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_.-]{0,63}$`)
// OS enumeration and eligibility are supplied by the privileged host adapter,
// never by an A2X request. Historical bindings remain for data ownership.
func PlanAccess(current AccessState,pinned map[string]string,accounts []Account,eligible []string,explicit []string,newID func()(string,error))(AccessPlan,error){
    result:=AccessPlan{State:AccessState{LegacyPrincipalID:current.LegacyPrincipalID,Principals:append([]identity.Principal{},current.Principals...)},Identities:map[string]string{},Allowed:[]Account{}}
    if len(accounts)>4096||len(current.Principals)>1024||len(pinned)>4096||newID==nil{return result,errors.New("invalid access inventory")}
    byUID:=map[uint32]Account{};byName:=map[string]Account{}
    for _,a:=range accounts{if !accountName.MatchString(a.Name)||a.Identity==""{return result,errors.New("invalid OS account")};if _,ok:=byUID[a.UID];ok{return result,errors.New("duplicate OS UID")};if _,ok:=byName[a.Name];ok{return result,errors.New("duplicate OS name")};byUID[a.UID]=a;byName[a.Name]=a}
    ids:=map[string]bool{};bound:=map[uint32]bool{}
    for _,p:=range current.Principals{a,ok:=byUID[p.UID];if !ok||a.Name!=p.Username||p.UID==0||!identity.ValidPrincipalID(p.ID)||ids[p.ID]||bound[p.UID]{return result,errors.New("existing principal binding conflict")};ids[p.ID]=true;bound[p.UID]=true}
    if !ids[current.LegacyPrincipalID]{return result,errors.New("missing legacy principal")}
    for name,value:=range pinned{result.Identities[name]=value}
    selected:=map[string]bool{};for _,name:=range eligible{selected[name]=true}
    if explicit!=nil{allow:=map[string]bool{};for _,name:=range explicit{allow[name]=true};for name:=range selected{if !allow[name]{delete(selected,name)}}}
    names:=[]string{};for name:=range selected{names=append(names,name)};sort.Strings(names)
    for _,name:=range names{
        a,ok:=byName[name];if !ok||a.UID==0{return result,errors.New("eligible OS account unavailable")}
        if previous,ok:=pinned[name];ok&&previous!=a.Identity{return result,errors.New("OS account was recreated; administrator rebind required")}
        result.Identities[name]=a.Identity;result.Allowed=append(result.Allowed,a)
        if !bound[a.UID]{id,err:=newID();if err!=nil{return result,err};if !identity.ValidPrincipalID(id)||ids[id]{return result,errors.New("invalid new principal ID")};ids[id]=true;bound[a.UID]=true;result.State.Principals=append(result.State.Principals,identity.Principal{UID:a.UID,Username:name,ID:id})}
    };return result,nil
}
// SyncAccess fails closed: first deny new socket admission, persist identity and
// principal bindings, then publish the exact allowlist. It does not revoke
// existing authenticated connections; that remains the core's responsibility.
func SyncAccess(plan AccessPlan,deny func()error,persist func(AccessPlan)error,allow func([]Account)error)error{
    if deny==nil||persist==nil||allow==nil{return errors.New("invalid access synchronization")}
    if err:=deny();err!=nil{return err}
    if err:=persist(plan);err!=nil{return err}
    if err:=allow(plan.Allowed);err!=nil{return errors.Join(err,deny())};return nil
}
