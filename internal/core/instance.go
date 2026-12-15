package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
)

// Instance is resolved from server configuration. An OAuth audience cannot
// select a system registration, even if it happens to equal its UUID.
type Instance struct{
    id string
    realm identity.Realm
    agent adapter.Definition
}

func ResolveInstance(realm identity.Realm,id,kind string)(Instance,error){
    d:=adapter.Lookup(kind)
    switch realm{
    case identity.Personal,identity.Delegated:
        if !identity.ValidPrincipalID(id)||!d.System(){return Instance{},ErrConfig}
    case identity.Consumer:
        if id==""||!d.System()||d.Text==adapter.NoText{return Instance{},ErrConfig}
    default:return Instance{},ErrConfig
    }
    return Instance{id,realm,d},nil
}

func(i Instance)Sessions(subject identity.Subject,action identity.Action)(session.Manager,error){
    sessions:=session.Bind(subject,i.realm,i.id)
    if err:=i.Check(sessions,subject.Resource().Owner,action);err!=nil{return session.Manager{},err}
    return sessions,nil
}

func(i Instance)Check(m session.Manager,owner string,action identity.Action)error{
    policy:=identity.Policy{Realm:i.realm,Instance:i.id,Tasks:i.agent.Tasks,ClientTools:i.agent.ClientTools}
    return m.Authorize(policy,owner,action)
}

func(s *Server)authorize(auth *identity.Connection,action identity.Action)(identity.Principal,error){
    p,err:=auth.Authorize();if err!=nil{return identity.Principal{},err}
    if s.grant!=nil{return s.grant.authorize(s.config,p,action)}
    instance,err:=ResolveInstance(identity.Personal,s.config.InstanceID,s.config.AgentType)
    if err!=nil{return identity.Principal{},err}
    if _,err=instance.Sessions(identity.PersonalSubject(instance.id,p),action);err!=nil{return identity.Principal{},err}
    return p,nil
}
