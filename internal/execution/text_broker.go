package execution

import (
    "agenux-cli/internal/multimedia"
    "maps"
    "agenux-cli/internal/attachment"
    "slices"
    "time"
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/session"
    "sync"
    "context"
    "path/filepath"
    "reflect"
)

// The unprivileged broker accepts only checked session handles. It has no
// native profiles, control socket or caller-provided paths. A turn may bind
// a restricted callback to the authenticated host through the gateway.
type TextBroker struct{
    instance,root string
    runtime TextRuntime
    acquire func()(TextRuntime,func(),error)
    slots executionSlots
    limit int
}

func NewTextBroker(instance,root string,rt TextRuntime,limit int)(*TextBroker,error){
    if limit<1||limit>256||instance==""||!filepath.IsAbs(root)||filepath.Clean(root)!=root||root=="/"{return nil,ErrIsolation}
    rt,_,err:=rt.resolve();if err!=nil{return nil,err}
    def:=adapter.Lookup(rt.Agent)
    rt.InputModes,err=multimedia.Resolve(rt.InputMedia,rt.InputModes,def.SupportsMedia)
    if err!=nil{return nil,err}
    if err=rt.checkMedia();err!=nil{return nil,err}
    rt.InputMedia=slices.Clone(rt.InputMedia)
    if rt.ModelPolicy!=""&&rt.ModelPolicy!=def.Application().ModelPolicy{return nil,ErrIsolation}
    if rt.WarmWorkers<0||rt.WarmWorkers>min(limit,32)||rt.WarmWorkers>0&&!def.Application().Prewarm{return nil,ErrIsolation}
    if first,release,err:=rt.acquire();err!=nil{return nil,err}else{
        defer release()
        if rt.WarmWorkers>0{rt.warm=newWorkerPool(first)}
    }
    return &TextBroker{instance:instance,root:root,runtime:rt,acquire:rt.acquire,limit:limit},nil
}

func(b *TextBroker)Capacity()int{return b.limit}
func(b *TextBroker)Close(){if b.runtime.warm!=nil{b.runtime.warm.close()}}
func(b *TextBroker)InputModes()map[string]string{return maps.Clone(b.runtime.InputModes)}
func(b *TextBroker)InputMedia()[]string{return slices.Clone(b.runtime.InputMedia)}
func(b *TextBroker)Binding()(name,id,agent string){return b.runtime.Instance,b.runtime.instanceID,b.runtime.Agent}

// A single-use invocation owns capacity until the sandbox has been reaped.
// A checkpoint may retain its revision lock without keeping a physical slot.
type TextInvocation interface{
    Complete(context.Context,*session.TextSession,func(string,string)error,func(string)error)error
    Close()
}

type textInvocation struct{
    mu sync.Mutex
    broker *TextBroker
    handle session.TextHandle
    id string
    runtime TextRuntime
    release,unlock func()
    files []attachment.File
    started bool
}

func(b *TextBroker)Begin(h session.TextHandle,id string)(TextInvocation,error){
    return b.BeginInput(h,id,nil)
}

func(b *TextBroker)BeginInput(h session.TextHandle,id string,files []attachment.File)(TextInvocation,error){
    if !h.CanSend(b.root,b.instance,id)||len(files)>attachment.MaxFiles||len(files)>0&&!h.CanReadAttachments(){return nil,ErrIsolation}
    for _,file:=range files{
        if !slices.Contains(b.runtime.InputMedia,file.MediaType){return nil,ErrIsolation}
    }
    release,err:=b.slots.reserveExecution(h.Key(),b.limit);if err!=nil{return nil,session.ErrLimit}
    rt,unlock,err:=b.acquire();if err!=nil{release();return nil,err}
    return &textInvocation{files:files,broker:b,handle:h,id:id,runtime:rt,release:release,unlock:unlock},nil
}

func(v *textInvocation)PinRevision()func(){
    v.mu.Lock();defer v.mu.Unlock()
    release:=v.unlock
    v.unlock=nil
    return release
}

func(v *textInvocation)Revision()string{
    if !adapter.Lookup(v.runtime.Agent).Application().Checkpoint{return ""}
    return v.runtime.entry
}

func(v *textInvocation)BindHostTools(tools adapter.HostTools)error{
    v.mu.Lock();defer v.mu.Unlock()
    if v.started||v.release==nil||v.runtime.tools!=nil||tools==nil||!adapter.Lookup(v.runtime.Agent).HasHostTools(){return ErrIsolation}
    v.runtime.tools=tools
    return nil
}

func(v *textInvocation)Close(){
    v.mu.Lock();defer v.mu.Unlock()
    if v.unlock!=nil{v.unlock();v.unlock=nil}
    if v.release!=nil{v.release();v.release=nil}
}

func(v *textInvocation)Complete(ctx context.Context,row *session.TextSession,bind func(string,string)error,emit func(string)error)error{
    v.mu.Lock();defer v.mu.Unlock()
    if v.started||v.release==nil{return ErrIsolation}
    v.started=true
    b,h,rt:=v.broker,v.handle,v.runtime
    if row==nil||row.ID!=v.id||!h.CanSend(b.root,b.instance,row.ID)||len(row.Turns)==0||emit==nil{return ErrIsolation}
    stored,err:=h.Read()
    if err!=nil||!reflect.DeepEqual(stored,*row)||stored.Turns[len(stored.Turns)-1].Status!="running"{return ErrIsolation}
    if err=rt.selectModel(ctx,b.root,stored);err!=nil{return err}
    if stored.Agent==""{
        if bind==nil||ctx.Err()!=nil||!h.CanSend(b.root,b.instance,row.ID){return ErrIsolation}
        if err=bind(rt.Agent,rt.Model);err!=nil{return err}
    }
    if ctx.Err()!=nil||!h.CanSend(b.root,b.instance,row.ID){return ErrIsolation}
    if len(v.files)>0&&!h.CanReadAttachments(){return ErrIsolation}
    for _,file:=range v.files{if file.Expires<=time.Now().Unix(){return ErrIsolation}}
    prepared,err:=rt.InputModes.Prepare(ctx,v.files,rt.convertMedia)
    if err!=nil{return err}
    if ctx.Err()!=nil||!h.CanSend(b.root,b.instance,row.ID)||len(prepared)>0&&!h.CanReadAttachments(){return ErrIsolation}
    for _,file:=range prepared{if file.Expires<=time.Now().Unix(){return ErrIsolation}}
    return rt.complete(ctx,ModelTurns(ctx,stored.Turns),prepared,emit)
}
