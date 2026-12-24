package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "context"
    "encoding/json"
    "testing"
)
func TestCapabilitiesReflectActualWiringAndAgentType(t *testing.T){
    s,_:=fixture(t);if s.capabilities()["nativePty"]!=false||s.initializeResult()["terminal"]!=false{t.Fatal("metadata core advertised native runtime")}
    s.terminals=&terminalRegistry{jobs:map[string]*execution.Managed{}}
    s.nativeTurn=func(context.Context,identity.Principal,string,execution.PiTurnRequest,func(context.Context,execution.ToolRequest)(execution.ToolResult,error),func(string,string)error)(execution.PiTurnResult,error){return execution.PiTurnResult{},nil}
    s.nativeHistory=func(context.Context,identity.Principal,string,*int)(adapter.HistoryPage,error){return adapter.HistoryPage{},nil}
    s.extension=func(context.Context,identity.Principal,string,map[string]json.RawMessage)(json.RawMessage,error){return nil,nil}
    methods:=map[string]bool{};for _,method:=range s.advertisedMethods(){if methods[method]{t.Fatal("duplicate method")};methods[method]=true}
    for _,name:=range []string{"terminal.open","terminal.control.acquire","session.stop","message/send","task.cancel","session.history","composer.catalog"}{if !methods[name]{t.Fatal("missing wired method",name)}}
    if s.capabilities()["nativePty"]!=true||s.capabilities()["clientTools"]!=true||s.capabilities()["delegatedTasks"]!=false{t.Fatal("wrong capabilities")}
    if s.terminalCapabilities()["readinessVersion"]!=1{t.Fatal("Pi readiness absent")};s.config.AgentType="opencode";if _,ok:=s.terminalCapabilities()["readinessVersion"];ok{t.Fatal("OpenCode claimed Pi readiness")}
}

func TestOpenCodeCommonCapabilitiesDoNotAdvertisePiTools(t *testing.T){
    s,_:=fixture(t);s.config.AgentType="opencode"
    s.nativeTurn=func(context.Context,identity.Principal,string,execution.PiTurnRequest,func(context.Context,execution.ToolRequest)(execution.ToolResult,error),func(string,string)error)(execution.PiTurnResult,error){return execution.PiTurnResult{},nil}
    s.nativeHistory=func(context.Context,identity.Principal,string,*int)(adapter.HistoryPage,error){return adapter.HistoryPage{},nil}
    s.extension=func(context.Context,identity.Principal,string,map[string]json.RawMessage)(json.RawMessage,error){return nil,nil}
    methods:=map[string]bool{};for _,m:=range s.advertisedMethods(){methods[m]=true};for _,m:=range []string{"task.send","message/send","task.cancel","session.history","composer.catalog"}{if !methods[m]{t.Fatal("missing OpenCode capability",m)}}
    if !methods["skill.search"]||!methods["skill.install"]||s.capabilities()["clientTools"]!=false{t.Fatal("Pi-only capabilities leaked")}
}
