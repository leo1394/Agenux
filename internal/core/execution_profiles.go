package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "context"
    "encoding/json"
    "os"
    "path/filepath"
    "strings"
)
type ExecutionProfile struct{UID uint32;Native adapter.Profile;External []adapter.ExternalTarget;History []adapter.HistorySource}
type boundProfile struct{uid uint32;native *adapter.Native}
func (s *Server) buildExecutionProfiles(profiles map[string]ExecutionProfile,socket string)(map[string]boundProfile,error){
    if len(profiles)==0||len(profiles)>128||!filepath.IsAbs(socket)||filepath.Clean(socket)!=socket{return nil,ErrConfig}
    result:=map[string]boundProfile{};uids:=map[uint32]bool{};homes:=map[string]bool{}
    for principal,profile:=range profiles{
        if !identity.ValidPrincipalID(principal)||profile.UID==0||profile.UID==uint32(os.Getuid())||uids[profile.UID]||profile.Native.Type!=s.config.AgentType{return nil,ErrConfig}
        home:="";for _,entry:=range profile.Native.Environment{if strings.HasPrefix(entry,"HOME="){home=strings.TrimPrefix(entry,"HOME=")}}
        if home==""||homes[home]{return nil,ErrConfig};homes[home]=true;uids[profile.UID]=true
        var creator adapter.Creator;if s.config.AgentType=="opencode"{creator=execution.IsolatedOpenCodeCreator(socket)}
        native,err:=adapter.New(s.state,s.sessions,profile.Native,creator);if err!=nil{return nil,err};result[principal]=boundProfile{profile.UID,native}
    };return result,nil
}
// Each authenticated principal receives its own immutable HOME/profile binding.
// An initialize/request field can neither add a profile nor select another one.
func (s *Server) wireExecutionProfiles(profiles map[string]ExecutionProfile,socket,runRoot string)error{
    s.mu.Lock();defer s.mu.Unlock()
    if s.closed||len(s.peers)!=0||s.terminals!=nil{return ErrConfig}
    if s.config.AgentType=="pi"&&(!filepath.IsAbs(runRoot)||filepath.Clean(runRoot)!=runRoot){return ErrConfig}
    bound,err:=s.buildExecutionProfiles(profiles,socket);if err!=nil{return err}
    sources:=[]adapter.HistorySource{};nativeProfiles:=map[string]adapter.Profile{};for principal,profile:=range profiles{nativeProfiles[principal]=profile.Native;for _,source:=range profile.History{if source.Principal!=principal{return ErrConfig};sources=append(sources,source)}}
    s.imports,err=adapter.NewImports(s.state,s.sessions,s.config.InstanceID,s.config.AgentType,sources,nativeProfiles,execution.ImportIsolatedHistory(socket));if err!=nil{return err}
    targets:=[]adapter.ExternalTarget{};for principal,profile:=range profiles{for _,target:=range profile.External{if target.Principal!=principal{return ErrConfig};targets=append(targets,target)}}
    if s.config.AgentType=="pi"{s.extension=func(ctx context.Context,owner identity.Principal,method string,p map[string]json.RawMessage)(json.RawMessage,error){
        if _,ok:=bound[owner.ID];!ok{return nil,execution.ErrIsolation};request:=execution.ExtensionRequest{Method:method}
        switch method{case "skill.search":if len(p)!=1{return nil,errTerminalParams};request.Query=stringParam(p,"query");case "skill.install":if len(p)!=2{return nil,errTerminalParams};request.Name=stringParam(p,"name");request.Source=stringParam(p,"source");case "composer.catalog":if len(p)!=0{return nil,errTerminalParams}}
        return execution.CallIsolatedExtension(ctx,socket,owner.ID,request)
    }}
    if s.config.AgentType=="opencode"{s.external,err=adapter.NewExternal(s.state,s.sessions,targets,execution.IsolatedExternalProbe(socket));if err!=nil{return err}}
    roots:=map[string]string{};for id,profile:=range profiles{roots[id]=profile.Native.DataRoot}
    s.projectDirectory=func(owner identity.Principal,id string)(string,error){root,ok:=roots[owner.ID];if !ok||!identity.ValidPrincipalID(id){return "",execution.ErrIsolation};return filepath.Join(root,owner.ID,"projects",id),nil}
    if s.config.AgentType=="pi"{s.nativeHistory=func(ctx context.Context,owner identity.Principal,sid string,before *int)(adapter.HistoryPage,error){return execution.ReadIsolatedHistory(ctx,socket,owner.ID,sid,before)}}
    if s.config.AgentType=="pi"{s.nativeTurn=func(ctx context.Context,owner identity.Principal,sid string,request execution.PiTurnRequest,tool func(context.Context,execution.ToolRequest)(execution.ToolResult,error),delta func(string,string)error)(execution.PiTurnResult,error){profile,ok:=bound[owner.ID];if !ok{return execution.PiTurnResult{},execution.ErrIsolation};plan,err:=profile.native.Plan(ctx,owner,sid);if err!=nil{return execution.PiTurnResult{},err};return execution.RunIsolatedPiTurn(ctx,socket,owner,sid,plan,request,tool,delta)}}
    if s.config.AgentType=="opencode"{
        s.extension=func(ctx context.Context,owner identity.Principal,method string,p map[string]json.RawMessage)(json.RawMessage,error){if method!="composer.catalog"{return nil,errUnsupported};if len(p)!=0{return nil,errTerminalParams};if _,ok:=bound[owner.ID];!ok{return nil,execution.ErrIsolation};return execution.CallIsolatedOpenCode(ctx,socket,owner.ID,"",adapter.Plan{},execution.OpenCodeRequest{Method:"catalog"})}
        s.nativeHistory=func(ctx context.Context,owner identity.Principal,sid string,before *int)(adapter.HistoryPage,error){
            empty:=adapter.HistoryPage{Messages:[]adapter.HistoryMessage{}};profile,ok:=bound[owner.ID];if !ok{return empty,execution.ErrIsolation};plan,err:=profile.native.ExistingPlan(ctx,owner,sid);if os.IsNotExist(err){if before!=nil&&*before!=0{return empty,adapter.ErrHistory};return empty,nil};if err!=nil{return empty,err}
            raw,err:=execution.CallIsolatedOpenCode(ctx,socket,owner.ID,sid,plan,execution.OpenCodeRequest{Method:"history",Before:before});if err!=nil{return empty,err};if json.Unmarshal(raw,&empty)!=nil{return empty,execution.ErrPiTurnProtocol};return empty,nil
        }
        s.nativeTurn=func(ctx context.Context,owner identity.Principal,sid string,request execution.PiTurnRequest,tool func(context.Context,execution.ToolRequest)(execution.ToolResult,error),delta func(string,string)error)(execution.PiTurnResult,error){
            result:=execution.PiTurnResult{};var catalog []json.RawMessage;if json.Unmarshal([]byte(request.Catalog),&catalog)!=nil||len(catalog)>0{return result,errUnsupported}
            profile,ok:=bound[owner.ID];if !ok{return result,execution.ErrIsolation};plan,err:=profile.native.Plan(ctx,owner,sid);if err!=nil{return result,err};if delta!=nil{if err=delta("working","");err!=nil{return result,err}}
            raw,err:=execution.CallIsolatedOpenCode(ctx,socket,owner.ID,sid,plan,execution.OpenCodeRequest{Method:"send",Turn:&request});if err!=nil{return result,err};if json.Unmarshal(raw,&result)!=nil{return result,execution.ErrPiTurnProtocol};if delta!=nil{if err=delta("",result.Text);err!=nil{return result,err}};return result,nil
        }
    }
    s.provisionProject=func(ctx context.Context,owner identity.Principal,id string)error{return execution.ProvisionProject(ctx,socket,owner.ID,id)}
    s.terminals=&terminalRegistry{jobs:map[string]*execution.Managed{},launch:func(ctx context.Context,owner identity.Principal,sid string,cols,rows int,catalog string)(*execution.Managed,error){
        profile,ok:=bound[owner.ID];if !ok{return nil,execution.ErrIsolation}
        if s.config.AgentType=="pi"{
            launch,err:=execution.NewIsolatedPiLauncher(profile.native,socket,runRoot,profile.uid,func(ctx context.Context,attachment string,request execution.ToolRequest)(execution.ToolResult,error){return s.dispatchTool(ctx,owner,sid,attachment,request)})
            if err!=nil{return nil,err};return launch(ctx,owner,sid,cols,rows,catalog)
        }
        if s.external!=nil{binding,found,err:=s.external.Binding(owner,sid);if err!=nil{return nil,err};if found{if err=execution.IsolatedExternalProbe(socket)(ctx,owner.ID,binding.TargetID,binding.BindingID);err!=nil{return nil,err};return execution.StartIsolatedExternal(ctx,socket,owner,sid,binding,cols,rows,catalog)}}
        launch,err:=execution.NewNativeLauncher(profile.native,execution.IsolatedStarter(socket));if err!=nil{return nil,err};return launch.Start(ctx,owner,sid,cols,rows,catalog)
    }};return nil
}
