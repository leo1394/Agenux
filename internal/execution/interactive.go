package execution

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "context"
    "encoding/json"
)

var ErrParameters=adapter.ErrParameters
type InteractiveProfile = adapter.InteractiveProfile
type InteractiveOperations struct{
    adapter.SessionOperations
    Launch func(context.Context,identity.Principal,string,int,int,string)(*Managed,error)
}

// Bind only the operations supported by the selected adapter. Neither a
// client request nor a resumed session can override the execution profile.
func Interactive(def adapter.Definition,socket,runRoot string,bound map[string]InteractiveProfile,external *adapter.External,dispatch func(context.Context,identity.Principal,string,string,ToolRequest)(ToolResult,error))InteractiveOperations{
    var ops InteractiveOperations
    ops.SessionOperations=def.BindSessions(bound,adapter.SessionBroker{
        IsolationError:ErrIsolation,
        Extension:func(ctx context.Context,owner string,req adapter.ExtensionRequest)(json.RawMessage,error){
            return CallIsolatedExtension(ctx,socket,owner,req)
        },
        History:func(ctx context.Context,owner,sid string,before *int)(adapter.HistoryPage,error){
            return ReadIsolatedHistory(ctx,socket,owner,sid,before)
        },
        Turn:func(ctx context.Context,owner identity.Principal,sid string,plan adapter.Plan,req adapter.TurnRequest,tool func(context.Context,ToolRequest)(ToolResult,error),delta func(string,string)error)(adapter.TurnResult,error){
            return RunIsolatedPiTurn(ctx,socket,owner,sid,plan,req,tool,delta)
        },
        Session:func(ctx context.Context,owner,sid string,plan adapter.Plan,req adapter.SessionRequest)(json.RawMessage,error){
            return CallIsolatedOpenCode(ctx,socket,owner,sid,plan,req)
        },
    })
    ops.Launch=func(ctx context.Context,owner identity.Principal,sid string,cols,rows int,catalog string)(*Managed,error){
        profile,ok:=bound[owner.ID];if !ok{return nil,ErrIsolation}
        if def.ClientTools{
            launch,err:=NewIsolatedPiLauncher(profile.Native,socket,runRoot,profile.UID,func(ctx context.Context,attachment string,request ToolRequest)(ToolResult,error){return dispatch(ctx,owner,sid,attachment,request)})
            if err!=nil{return nil,err};return launch(ctx,owner,sid,cols,rows,catalog)
        }
        if external!=nil{binding,found,err:=external.Binding(owner,sid);if err!=nil{return nil,err};if found{if err=IsolatedExternalProbe(socket)(ctx,owner.ID,binding.TargetID,binding.BindingID);err!=nil{return nil,err};return StartIsolatedExternal(ctx,socket,owner,sid,binding,cols,rows,catalog)}}
        launch,err:=NewNativeLauncher(profile.Native,IsolatedStarter(socket));if err!=nil{return nil,err};return launch.Start(ctx,owner,sid,cols,rows,catalog)
    }
    return ops
}
