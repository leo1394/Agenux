package execution

import (
    agentruntime "agenux-cli/internal/runtime"
    "errors"

    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
)

func(p *IsolatedPolicy) revisions(profile adapter.Profile) agentruntime.RuntimeRevisions {
    // The production control account and data root survive service binary upgrades.
    return agentruntime.RuntimeRevisions{Root:agentruntime.RevisionRoot(profile,p.controlUID),Native:profile}
}
func(p *IsolatedPolicy) ManagedRuntime(agent string) (agentruntime.RuntimeRevisions,error) {
    var revisions agentruntime.RuntimeRevisions
    if p==nil||len(p.profiles)==0{return revisions,ErrIsolation}
    for _,profile:=range p.profiles {
        n:=profile.Native
        if n.Type!=agent || !adapter.Lookup(agent).System() {return revisions,errors.New("incompatible managed runtime profile")}
        if revisions.Root!="" && (n.DataRoot!=revisions.Native.DataRoot || n.Executable!=revisions.Native.Executable || n.PiEntry!=revisions.Native.PiEntry || n.Bridge!=revisions.Native.Bridge) {return revisions,errors.New("instance has different runtime profiles")}
        revisions=p.revisions(n)
    }
    return revisions,nil
}
func(p *IsolatedPolicy) acquireRuntime(n adapter.Profile,taskKey string)(string,func(),error){
    if p.delegatedKey!=""{taskKey=p.delegatedKey}
    realm:=identity.Personal
    if taskKey!=""{realm=identity.Delegated}
    r:=agentruntime.RuntimeRevisions{Native:n}
    if p.manageRuntime{
        if !adapter.Lookup(n.Type).System(){return "",func(){},ErrIsolation}
        r=p.revisions(n)
        if err:=r.Init();err!=nil{return "",func(){},err}
    }
    return r.Acquire(taskKey,realm)
}
