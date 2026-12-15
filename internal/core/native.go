package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "context"
)

// wireNative is deliberately package-private until the isolated execution
// backend and adapter run channel meet the release gate. Call before accepting
// any connection; no RPC can install or change a profile/launcher.
func (s *Server) wireNative(profile adapter.Profile,create adapter.Creator,start execution.PlanStarter)error{
    s.mu.Lock();defer s.mu.Unlock()
    if s.closed||s.peers.Count()!=0||s.terminals!=nil||profile.Type!=s.config.AgentType{return ErrConfig}
    native,err:=adapter.New(s.state,s.sessions,profile,create);if err!=nil{return err}
    launcher,err:=execution.NewNativeLauncher(native,start);if err!=nil{return err}
    s.terminals=&terminalRegistry{jobs:map[string]*execution.Managed{},launch:func(ctx context.Context,owner identity.Principal,sid string,cols,rows int,catalog string)(*execution.Managed,error){return launcher.Start(ctx,owner,sid,cols,rows,catalog)}}
    return nil
}

// Isolated multi-principal setup is implemented by wireExecutionProfiles.
