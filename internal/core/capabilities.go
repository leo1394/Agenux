package core

func(s *Server)terminalCapabilities()map[string]any{
    result:=map[string]any{"version":1,"geometryVersion":1,"takeoverPolicy":"direct","exclusiveSession":true,"exclusiveRecoveryVersion":1};if s.config.AgentType=="pi"{result["readinessVersion"]=1};return result
}
func(s *Server)capabilities()map[string]any{
    result:=map[string]any{"workspaceIsolation":"principal-v1","nativePty":s.terminals!=nil,"clientTools":s.nativeTurn!=nil&&s.config.AgentType=="pi","delegatedTasks":s.tasks!=nil&&s.taskWorkerDone!=nil,"usage":"when-reported"}
    if s.terminals!=nil{result["terminalMultiplex"]=s.terminalCapabilities()}
    return result
}
func(s *Server)initializeResult()map[string]any{
    result:=map[string]any{"version":1,"type":s.config.AgentType,"terminal":s.terminals!=nil,"mfaRequired":true}
    if s.terminals!=nil{result["terminalMultiplex"]=s.terminalCapabilities()};return result
}
