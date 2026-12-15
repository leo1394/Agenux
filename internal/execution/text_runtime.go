package execution

import (
    "agenux-cli/internal/multimedia"
    "agenux-cli/internal/attachment"
    agentruntime "agenux-cli/internal/runtime"
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/session"
    "agenux-cli/internal/identity"
    "context"
    "errors"
    "os"
    "path/filepath"
    "strings"
)

// TextRuntime selects a managed CLI by instance. The only request data is
// the current session's completed conversation and the new user message.
type TextRuntime struct {
    tools adapter.HostTools
    InputMedia []string
    InputModes multimedia.Modes
    WhisperModel string
    OCRLanguage string
    CAFile string
    Model string
    Instance string
    instanceID string
    Agent string
    Bundle string
    ManagedRoot string
    BunExecutable string
    ModelPolicy string
    entry string
    CodexAuthFile string
    ProviderProxySocket string
}

// Bind a deployment name once, then recheck the immutable instance ID on
// every invocation. The audience and all consumer credentials stay separate.
func(rt TextRuntime)bind(b agentruntime.RuntimeBinding)(TextRuntime,error){
    def:=adapter.Lookup(b.Agent)
    if !agentruntime.RuntimeNameOK(rt.Instance)||rt.Instance!=b.Name||!identity.ValidPrincipalID(b.ID)||
        rt.instanceID!=""&&rt.instanceID!=b.ID||rt.Agent!=""&&rt.Agent!=b.Agent||
        !def.System()||def.Text==adapter.NoText||b.Root==""||b.Executable==""{return rt,agentruntime.ErrRuntimeInstance}
    if rt.Bundle!=""||rt.ManagedRoot!=""||rt.BunExecutable!=""{
        return rt,errors.New("Runtime.Instance cannot be combined with Bundle, ManagedRoot or BunExecutable")
    }
    rt.Agent,rt.instanceID=b.Agent,b.ID
    if rt.Model==""{rt.Model=def.Application().DefaultModel}
    return rt,nil
}

func(rt TextRuntime)resolve()(TextRuntime,agentruntime.RuntimeRevisions,error){
    if rt.Instance==""{
        return rt,agentruntime.RuntimeRevisions{},errors.New("managed CLI requires Runtime.Instance; remove Bundle, ManagedRoot and BunExecutable")
    }
    b,err:=agentruntime.LookupRuntime(rt.Instance);if err!=nil{return rt,agentruntime.RuntimeRevisions{},err}
    rt,err=rt.bind(b);if err!=nil{return rt,agentruntime.RuntimeRevisions{},err}
    return rt,b.Revisions(),nil
}

func(rt TextRuntime)acquire()(TextRuntime,func(),error){
    rt,revisions,err:=rt.resolve();if err!=nil{return rt,nil,err}
    if adapter.Lookup(rt.Agent).UsesBridge(){rt.BunExecutable=revisions.Native.Executable}
    entry,release,err:=revisions.Acquire("",identity.Consumer)
    if err!=nil{return rt,release,err}
    if entry==""{release();return rt,nil,agentruntime.ErrRuntimeInstance}
    rt.entry=entry
    if err=rt.validate();err!=nil{release();return rt,nil,err}
    return rt,release,nil
}

func(rt *TextRuntime)selectModel(ctx context.Context,root string,row session.TextSession)error{
    if row.Agent!=""||row.Model!=""{
        if row.Agent!=rt.Agent||row.Model==""{return ErrIsolation}
        rt.Model=row.Model
    }else if rt.ModelPolicy!=""&&len(row.Turns)==1{
        models:=adapter.Lookup(rt.Agent).Models()
        if models.Policy!=rt.ModelPolicy{return ErrIsolation}
        path:=filepath.Join(root,models.StateKey)
        current,err:=currentModel(models,path);if err!=nil{return err}
        model,err:=models.Select(current,rt.Model,func(floor string)(string,error){return rt.catalogue(ctx,floor)})
        if err!=nil{return err}
        if err=advanceModel(models,path,model);err!=nil{return err}
        rt.Model=model
    }
    return rt.validate()
}

func(rt TextRuntime)validate()error{
    if rt.Model==""||strings.HasPrefix(rt.Model,"-")||strings.ContainsAny(rt.Model,"\x00\r\n"){return errors.New("consumer model required")}
    mode:=adapter.Lookup(rt.Agent).Application().Mode
    if mode!=adapter.HeadlessCLI&&rt.ProviderProxySocket!=""{return ErrIsolation}
    switch mode{
    case adapter.HeadlessCLI:
        if rt.instanceID==""||rt.Instance==""||rt.entry==""||rt.CodexAuthFile!=""{return ErrIsolation}
        if rt.ProviderProxySocket==""||rt.CAFile==""{return errors.New("headless CLI requires a dedicated ProviderProxySocket and CAFile")}
        return rt.checkHeadless()
    case adapter.RestrictedGateway:return rt.validateCodex()
    case adapter.SandboxCLI:
        if os.Geteuid()==0{return ErrIsolation}
        if rt.entry==""||rt.Instance==""{return ErrIsolation}
        return checkSandbox()
    default:return errors.New("unknown consumer agent")
    }
}

func(rt TextRuntime)complete(ctx context.Context,turns []session.TextTurn,files []attachment.File,emit func(string)error)error{
    data,err:=adapter.Lookup(rt.Agent).PrepareInput(turns,files);if err!=nil{return err}
    return rt.sandbox(ctx,data,emit)
}
