package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/terminal"
)

func(s *Server)terminalCapabilities()map[string]any{
    result:=map[string]any{"version":1,"geometryVersion":1,"takeoverPolicy":"direct","exclusiveSession":true,"exclusiveRecoveryVersion":1};if terminal.ViewportsEnabled(){result["viewportVersion"]=1};if adapter.Lookup(s.config.AgentType).TerminalOnly(){result["nativeResume"]=false};if adapter.Lookup(s.config.AgentType).ClientTools{result["readinessVersion"]=1};return result
}
func(s *Server)capabilities()map[string]any{
    result:=map[string]any{"workspaceIsolation":"principal-v1","nativePty":s.terminals!=nil,"clientTools":s.nativeTurn!=nil&&adapter.Lookup(s.config.AgentType).ClientTools,"delegatedTasks":s.tasks!=nil&&s.taskWorkerDone!=nil,"usage":"when-reported"}
    if s.bindings!=nil&&s.tasks!=nil{result["delegatedNative"]=true;result["delegatedTasks"]=true}
    if s.grant!=nil{result["nativeTasks"]=map[string]any{"version":1,"turn":s.nativeTurn!=nil,"terminal":true}}
    if s.taskWorkerDone!=nil{result["delegatedBackground"]=true}
    if s.terminals!=nil{result["terminalMultiplex"]=s.terminalCapabilities()}
    return result
}
func(s *Server)initializeResult()map[string]any{
    result:=map[string]any{"version":1,"type":s.config.AgentType,"terminal":s.terminals!=nil,"mfaRequired":true}
    if s.bindings!=nil&&s.tasks!=nil{result["delegatedNative"]=true}
    if s.terminals!=nil{result["terminalMultiplex"]=s.terminalCapabilities()};return result
}
