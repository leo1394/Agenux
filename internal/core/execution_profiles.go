package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "context"
    "os"
    "path/filepath"
    "strings"
    "slices"
)
type ExecutionProfile struct{TaskExecutor *execution.TaskIdentity;UID uint32;Native adapter.Profile;External []adapter.ExternalTarget;History []adapter.HistorySource}
func (s *Server) buildExecutionProfiles(profiles map[string]ExecutionProfile,socket string)(map[string]execution.InteractiveProfile,error){
    if len(profiles)==0||len(profiles)>128||!filepath.IsAbs(socket)||filepath.Clean(socket)!=socket{return nil,ErrConfig}
    result:=map[string]execution.InteractiveProfile{};uids:=map[uint32]bool{};homes:=map[string]bool{}
    for principal,profile:=range profiles{
        if !identity.ValidPrincipalID(principal)||profile.UID==0||profile.UID==uint32(os.Getuid())||uids[profile.UID]||profile.Native.Type!=s.config.AgentType{return nil,ErrConfig}
        home:="";for _,entry:=range profile.Native.Environment{if strings.HasPrefix(entry,"HOME="){home=strings.TrimPrefix(entry,"HOME=")}}
        if home==""||homes[home]{return nil,ErrConfig};homes[home]=true;uids[profile.UID]=true
        var creator adapter.Creator;def:=adapter.Lookup(profile.Native.Type)
        if !def.System()||!def.External&&len(profile.External)>0||!def.Imports&&len(profile.History)>0{return nil,ErrConfig}
        if def.ConfigKey!=""&&!slices.Contains(profile.Native.Environment,def.ConfigPath(profile.Native,principal)){return nil,ErrConfig}
        if def.CreatesSession(){creator=execution.IsolatedCreator(socket,profile.Native.Type)}
        native,err:=adapter.New(s.state,s.sessions,profile.Native,creator);if err!=nil{return nil,err};result[principal]=execution.InteractiveProfile{UID:profile.UID,Native:native}
    };return result,nil
}
// Each authenticated principal receives its own immutable HOME/profile binding.
// An initialize/request field can neither add a profile nor select another one.
func (s *Server) wireExecutionProfiles(profiles map[string]ExecutionProfile,socket,runRoot string)error{
    s.mu.Lock();defer s.mu.Unlock()
    if s.closed||s.peers.Count()!=0||s.terminals!=nil{return ErrConfig}
    def:=adapter.Lookup(s.config.AgentType)
    if def.ClientTools&&(!filepath.IsAbs(runRoot)||filepath.Clean(runRoot)!=runRoot){return ErrConfig}
    bound,err:=s.buildExecutionProfiles(profiles,socket);if err!=nil{return err}
    sources:=[]adapter.HistorySource{};nativeProfiles:=map[string]adapter.Profile{};for principal,profile:=range profiles{nativeProfiles[principal]=profile.Native;for _,source:=range profile.History{if source.Principal!=principal{return ErrConfig};sources=append(sources,source)}}
    if def.Imports{s.imports,err=adapter.NewImports(s.state,s.sessions,s.config.InstanceID,s.config.AgentType,sources,nativeProfiles,execution.ImportIsolatedHistory(socket));if err!=nil{return err}}
    targets:=[]adapter.ExternalTarget{};for principal,profile:=range profiles{for _,target:=range profile.External{if target.Principal!=principal{return ErrConfig};targets=append(targets,target)}}
    if def.External{s.external,err=adapter.NewExternal(s.state,s.sessions,targets,execution.IsolatedExternalProbe(socket));if err!=nil{return err}}
    roots:=map[string]string{};for id,profile:=range profiles{roots[id]=profile.Native.DataRoot}
    s.projectDirectory=func(owner identity.Principal,id string)(string,error){root,ok:=roots[owner.ID];if !ok||!identity.ValidPrincipalID(id){return "",execution.ErrIsolation};return filepath.Join(root,owner.ID,"projects",id),nil}
    s.provisionProject=func(ctx context.Context,owner identity.Principal,id string)error{return execution.ProvisionProject(ctx,socket,owner.ID,id)}
    ops:=execution.Interactive(def,socket,runRoot,bound,s.external,s.dispatchTool)
    s.nativeTurn,s.extension,s.nativeHistory=ops.Turn,ops.Extension,ops.History
    s.terminals=&terminalRegistry{jobs:map[string]*execution.Managed{},launch:ops.Launch}
    return nil
}
