package adapter

import (
    "agenux-cli/internal/identity"
    "context"
    "encoding/json"
    "errors"
    "testing"
)

func TestSkillDispatchUsesBoundPrincipal(t *testing.T){
    for _,kind:=range []string{"pi","opencode","codex"}{
        t.Run(kind,func(t *testing.T){
            called:=0
            broker:=SessionBroker{IsolationError:errors.New("not bound"),Extension:func(_ context.Context,id string,r ExtensionRequest)(json.RawMessage,error){
                called++
                if id!="owner"||r.Name!="example"||r.Source!="org/repo"||r.Method!="skill.install"{t.Fatal(id,r)}
                return nil,nil
            }}
            ops:=Lookup(kind).BindSessions(map[string]InteractiveProfile{"owner":{}},broker)
            params:=map[string]json.RawMessage{"name":json.RawMessage(`"example"`),"source":json.RawMessage(`"org/repo"`)}
            for _,id:=range []string{"other","owner"}{
                _,err:=ops.Extension(context.Background(),identity.Principal{ID:id},"skill.install",params)
                if id=="owner"&&err!=nil||id=="other"&&err!=broker.IsolationError{t.Fatal(err)}
            }
            if called!=1{t.Fatal(called)}
        })
    }
}

func TestPluginsRPCParameters(t *testing.T){
    for _,r:=range []ExtensionRequest{
        {Method:"plugins.list",Type:"app"},{Method:"plugins.info",Name:"example",Type:"mcp"},
        {Method:"plugins.install",Name:"example",Source:"org/repo"},{Method:"plugins.remove",Name:"example"},
    }{if !r.ValidPlugin(){t.Fatal(r)}}
    for _,r:=range []ExtensionRequest{
        {Method:"plugins.remove",Name:"example",Type:"app"},{Method:"plugins.install",Name:"example",Source:"local"},
        {Method:"plugins.list",Type:"mcp-app"},{Method:"plugins.install",Name:"example",Source:"org/repo",Type:"plugin"},
    }{if r.ValidPlugin(){t.Fatal(r)}}
}
