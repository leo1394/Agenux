package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/execution"
    "context"
    "os"
    "path/filepath"
)

// One OS account, private socket and mandatory MFA. System deployments
// continue to require their own isolated profiles and launcher.
func OpenUserInstance(config Config,profile adapter.UserProfile)(*Server,error){
    if os.Getuid()==0||config.AgentType!=profile.Type||config.Home!=filepath.Join(profile.Root,"state")||profile.Validate()!=nil{return nil,ErrConfig}
    principals,err:=identity.ReadPrincipals(filepath.Join(config.Home,"principals.json"))
    owner,ok:=principals[uint32(os.Getuid())]
    if err!=nil||!ok||len(principals)!=1||!identity.SystemAccess(owner){return nil,ErrConfig}
    s,err:=openCore(config);if err!=nil{return nil,err}
    s.terminals=&terminalRegistry{jobs:map[string]*execution.Managed{},launch:func(ctx context.Context,p identity.Principal,sid string,cols,rows int,catalog string)(*execution.Managed,error){
        if p!=owner||!identity.ValidPrincipalID(sid){return nil,ErrConfig}
        row,e:=s.sessions.Usable(p,sid);if e!=nil{return nil,e}
        if row.ProjectID!=""{return nil,errUnsupported}
        plan,e:=profile.Plan(sid);if e!=nil{return nil,e}
        plan.Principal=p.ID
        child,e:=execution.StartLocalNativePlan(ctx,p,sid,plan,cols,rows);if e!=nil{return nil,e}
        job,e:=execution.Manage(child,catalog);if e!=nil{child.Stop();child.Wait();return nil,e}
        return job,nil
    }}
    return s,nil
}
