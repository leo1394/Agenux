//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/execution/process"
    "agenux-cli/internal/adapter"
    "testing"
)

func TestOpenCodeBrokerRequestRejectsMixedCapabilities(t *testing.T){
    for _,r:=range []OpenCodeRequest{{Method:"shell"},{Method:"send"},{Method:"catalog",Turn:&PiTurnRequest{}},{Method:"history",Before:func()*int{n:=-1;return &n}()},{Method:"send",Turn:&PiTurnRequest{Text:"fixed",Catalog:`[{"name":"clientTool"}]`}}}{if r.Valid(){t.Fatal("invalid request accepted",r.Method)}}
    for _,r:=range []OpenCodeRequest{{Method:"catalog"},{Method:"history"},{Method:"send",Turn:&PiTurnRequest{Text:"fixed",Catalog:"[]"}}}{if !r.Valid(){t.Fatal("valid operation rejected",r.Method)}}
}

func TestOpenCodeCreationRejectsMissingContext(t *testing.T){
    if _,err:=process.CreateOpenCode(nil,adapter.Plan{},nil);err!=ErrPlan{t.Fatal("missing context",err)}
}
