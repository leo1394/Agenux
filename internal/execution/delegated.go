package execution

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "context"
    "path/filepath"
)

// Only this routing information crosses private IPC. The broker independently
// selects the account, executable, storage root and environment from its policy.
type NativeRoute struct{Owner,Grant,Profile string}
type nativeRouteKey struct{}
func(r NativeRoute)Context(ctx context.Context)context.Context{return context.WithValue(ctx,nativeRouteKey{},&r)}
func nativeRoute(ctx context.Context)*NativeRoute{
    r,_:=ctx.Value(nativeRouteKey{}).(*NativeRoute)
    return r
}

// Optional imports and external sessions must be provisioned for a specific
// grant. An owner resource is never implicitly shared with a delegated client.
func(p IsolatedProfile)validDelegatedResources(owners map[string]bool)bool{
    t:=p.TaskExecutor
    if len(t.History)+len(t.External)==0{return true}
    native:=false
    for _,item:=range p.Tasks{if item.Protocol=="native"{native=true}}
    if !native||len(t.History)>128||len(t.External)>128{return false}
    d:=adapter.Lookup(p.Native.Type)
    sources,targets:=map[string]bool{},map[string]bool{}
    for _,v:=range t.History{
        key:=v.Principal+":"+v.ID
        if !d.Imports||owners[v.Principal]||v.Type!=p.Native.Type||adapter.ValidateHistorySource(v)!=nil||sources[key]{return false}
        sources[key]=true
    }
    for _,v:=range t.External{
        key:=v.Principal+":"+v.ID
        if _,err:=adapter.ExternalFingerprint(v);err!=nil||!d.External||owners[v.Principal]||v.Executable!=p.Native.Executable||targets[key]{return false}
        targets[key]=true
    }
    return true
}

func(p IsolatedProfile)DelegatedProfile(r NativeRoute)(IsolatedProfile,error){
    if r.Owner!=p.Principal||!identity.ValidPrincipalID(r.Owner)||!identity.ValidPrincipalID(r.Grant)||r.Owner==r.Grant||
        p.TaskExecutor==nil||p.TaskExecutor.UID==0||p.TaskExecutor.GID==0||p.TaskExecutor.Username==""||
        p.TaskExecutor.UID==p.UID||p.TaskExecutor.GID==p.GID||p.TaskExecutor.Home==p.Home||
        !filepath.IsAbs(p.TaskExecutor.Home)||filepath.Clean(p.TaskExecutor.Home)!=p.TaskExecutor.Home||p.TaskExecutor.Home=="/"{return IsolatedProfile{},ErrIsolation}
    for _,contract:=range p.Tasks{
        if contract.Name!=r.Profile||contract.Protocol!="native"||!validFixedProfile(contract){continue}
        fixed,err:=p.fixedExecutor();if err!=nil{return IsolatedProfile{},err}
        fixed.Principal=r.Grant
        fixed.TaskExecutor=nil;fixed.Tasks=nil;fixed.External=nil;fixed.History=nil
        for _,v:=range p.TaskExecutor.History{if v.Principal==r.Grant{fixed.History=append(fixed.History,v)}}
        for _,v:=range p.TaskExecutor.External{if v.Principal==r.Grant{fixed.External=append(fixed.External,v)}}
        d:=adapter.Lookup(fixed.Native.Type)
        if !d.System()||!d.Tasks{return IsolatedProfile{},ErrIsolation}
        base:=filepath.Join(fixed.Native.DataRoot,r.Grant)
        for _,dir:=range d.Storage(){
            fixed.Native.Environment=append(fixed.Native.Environment,dir.Key+"="+filepath.Join(base,dir.Directory))
        }
        return fixed,nil
    }
    return IsolatedProfile{},ErrIsolation
}

func(p *IsolatedPolicy)routed(request BrokerRequest)(*IsolatedPolicy,error){
    r:=request.Delegation
    if r==nil{return p,nil}
    if request.Principal!=r.Grant{return nil,ErrIsolation}
    if _,exists:=p.profiles[r.Grant];exists{return nil,ErrIsolation}
    switch request.Operation{
    case "","launch","create","project","extension","history","history-import","external","external-probe","pi-turn","opencode":
    default:return nil,ErrIsolation
    }
    fixed,err:=p.profiles[r.Owner].DelegatedProfile(*r);if err!=nil{return nil,err}
    switch request.Operation{
    case "external","external-probe":if len(fixed.External)==0{return nil,ErrIsolation}
    case "history-import":if len(fixed.History)==0{return nil,ErrIsolation}
    }
    return &IsolatedPolicy{instanceID:p.instanceID,manageRuntime:p.manageRuntime,controlUID:p.controlUID,controlGID:p.controlGID,
        channelRoot:p.channelRoot,delegatedKey:"native:"+r.Owner+":"+r.Grant,profiles:map[string]IsolatedProfile{r.Grant:fixed}},nil
}
