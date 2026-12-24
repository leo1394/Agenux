package adapter

import (
    "agenux-cli/internal/identity"
    "context"
    "encoding/json"
    "errors"
    "os"
)

type ExtensionRequest struct{Method string `json:"method"`;Query string `json:"query,omitempty"`;Name string `json:"name,omitempty"`;Source string `json:"source,omitempty"`;Type string `json:"type,omitempty"`}
var ErrParameters=errors.New("INVALID_TERMINAL_PARAMS")

type InteractiveProfile struct{UID uint32;Native *Native}
type SessionOperations struct{
    Extension func(context.Context,identity.Principal,string,map[string]json.RawMessage)(json.RawMessage,error)
    History func(context.Context,identity.Principal,string,*int)(HistoryPage,error)
    Turn func(context.Context,identity.Principal,string,TurnRequest,func(context.Context,ToolRequest)(ToolResult,error),func(string,string)error)(TurnResult,error)
}

// The broker supplies a closed set of operations. Protocol mapping and
// capability selection stay here, without access to IPC or OS credentials.
type SessionBroker struct{
    IsolationError error
    Extension func(context.Context,string,ExtensionRequest)(json.RawMessage,error)
    History func(context.Context,string,string,*int)(HistoryPage,error)
    Turn func(context.Context,identity.Principal,string,Plan,TurnRequest,func(context.Context,ToolRequest)(ToolResult,error),func(string,string)error)(TurnResult,error)
    Session func(context.Context,string,string,Plan,SessionRequest)(json.RawMessage,error)
}

func(def Definition)BindSessions(bound map[string]InteractiveProfile,broker SessionBroker)SessionOperations{
    var ops SessionOperations
    value:=func(params map[string]json.RawMessage,key string)string{var v string;json.Unmarshal(params[key],&v);return v}
    if def.Skills{ops.Extension=func(ctx context.Context,owner identity.Principal,method string,p map[string]json.RawMessage)(json.RawMessage,error){
        if _,ok:=bound[owner.ID];!ok{return nil,broker.IsolationError};request:=ExtensionRequest{Method:method}
        switch method{
        case "plugins.list","plugins.info","plugins.search","plugins.install","plugins.enable","plugins.disable","plugins.update","plugins.remove":
            for key,raw:=range p{
                var v string
                if json.Unmarshal(raw,&v)!=nil||v==""{return nil,ErrParameters}
                switch key{
                case "type":request.Type=v
                case "name":request.Name=v
                case "source":request.Source=v
                case "query":request.Query=v
                default:return nil,ErrParameters
                }
            }
            if !request.ValidPlugin(){return nil,ErrParameters}
        case "skill.search":if len(p)!=1{return nil,ErrParameters};request.Query=value(p,"query");case "skill.install":if len(p)!=2{return nil,ErrParameters};request.Name=value(p,"name");request.Source=value(p,"source");case "composer.catalog":
            if def.Protocol()==ThreadProtocol{return nil,identity.ErrUnsupported}
            if len(p)!=0{return nil,ErrParameters}
            if def.Protocol()==SessionAPI{return broker.Session(ctx,owner.ID,"",Plan{},SessionRequest{Method:"catalog"})}
        default:return nil,identity.ErrUnsupported}
        return broker.Extension(ctx,owner.ID,request)
    }}
    if def.Protocol()==BridgeProtocol{ops.History=func(ctx context.Context,owner identity.Principal,sid string,before *int)(HistoryPage,error){return broker.History(ctx,owner.ID,sid,before)}}
    if def.Protocol()==BridgeProtocol{ops.Turn=func(ctx context.Context,owner identity.Principal,sid string,request TurnRequest,tool func(context.Context,ToolRequest)(ToolResult,error),delta func(string,string)error)(TurnResult,error){profile,ok:=bound[owner.ID];if !ok{return TurnResult{},broker.IsolationError};plan,err:=profile.Native.Plan(ctx,owner,sid);if err!=nil{return TurnResult{},err};return broker.Turn(ctx,owner,sid,plan,request,tool,delta)}}
    if def.Protocol()==SessionAPI{
        ops.History=func(ctx context.Context,owner identity.Principal,sid string,before *int)(HistoryPage,error){
            empty:=HistoryPage{Messages:[]HistoryMessage{}};profile,ok:=bound[owner.ID];if !ok{return empty,broker.IsolationError};plan,err:=profile.Native.ExistingPlan(ctx,owner,sid);if os.IsNotExist(err){if before!=nil&&*before!=0{return empty,ErrHistory};return empty,nil};if err!=nil{return empty,err}
            raw,err:=broker.Session(ctx,owner.ID,sid,plan,SessionRequest{Method:"history",Before:before});if err!=nil{return empty,err};if json.Unmarshal(raw,&empty)!=nil{return empty,ErrTurnProtocol};return empty,nil
        }
        ops.Turn=func(ctx context.Context,owner identity.Principal,sid string,request TurnRequest,tool func(context.Context,ToolRequest)(ToolResult,error),delta func(string,string)error)(TurnResult,error){
            result:=TurnResult{};var catalog []json.RawMessage;if json.Unmarshal([]byte(request.Catalog),&catalog)!=nil||len(catalog)>0{return result,identity.ErrUnsupported}
            profile,ok:=bound[owner.ID];if !ok{return result,broker.IsolationError};plan,err:=profile.Native.Plan(ctx,owner,sid);if err!=nil{return result,err};if delta!=nil{if err=delta("working","");err!=nil{return result,err}}
            raw,err:=broker.Session(ctx,owner.ID,sid,plan,SessionRequest{Method:"send",Turn:&request});if err!=nil{return result,err};if json.Unmarshal(raw,&result)!=nil{return result,ErrTurnProtocol};if delta!=nil{if err=delta("",result.Text);err!=nil{return result,err}};return result,nil
        }
    }
    return ops
}

// Remote clients can inspect native entries. Native configuration changes
// require the local administrator CLI.
func(r ExtensionRequest)ValidPlugin()bool{
    if len(r.Name)>180||len(r.Query)>512||len(r.Source)>140{return false}
    switch r.Type{case "","skill","plugin","app","mcp":default:return false}
    switch r.Method{
    case "plugins.list":return r.Query==""&&r.Name==""&&r.Source==""
    case "plugins.info":return r.Query==""&&r.Name!=""&&r.Source==""
    }
    if r.Type!=""&&r.Type!="skill"{return false}
    switch r.Method{
    case "plugins.search":return r.Query!=""&&r.Name==""&&r.Source==""
    case "plugins.install":return r.Query==""&&r.Name!=""&&r.Source!=""&&r.Source!="local"
    case "plugins.enable","plugins.disable","plugins.update","plugins.remove":return r.Query==""&&r.Name!=""&&r.Source==""
    }
    return false
}
