package core

import (
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/attachment/storage"
    "agenux-cli/internal/identity"
    sessions "agenux-cli/internal/session"
    "context"
    "io"
    "log"
    "slices"
    "time"
)

type Capabilities struct{
    AppContextVersion int `json:"app_context_version,omitempty"`
    AppContext bool `json:"app_context"`
    ClientTools bool `json:"client_tools,omitempty"`
    Modes map[string]string `json:"input_modes"`
    Media []string `json:"input_media"`
    Upload bool `json:"upload"`
    Read bool `json:"read"`
    Delete bool `json:"delete"`
    MaxBytes int `json:"max_bytes"`
    MaxTurnBytes int `json:"max_turn_bytes"`
    MaxFiles int `json:"max_files"`
    Lifetime int `json:"lifetime_seconds"`
}

func(g *TextService)Capabilities(m sessions.Manager)(Capabilities,error){
    c:=Capabilities{Media:[]string{},Modes:map[string]string{}}
    if err:=g.check(m,identity.ReadSession);err!=nil{return c,err}
    c.AppContext=true
    c.AppContextVersion=2
    c.ClientTools=g.supportsTools(m)
    c.Read=g.check(m,identity.ReadAttachment)==nil
    c.Delete=g.check(m,identity.DeleteAttachment)==nil
    if c.Read&&g.check(m,identity.SendText)==nil&&len(g.media)>0{
        c.Media=slices.Clone(g.media)
        c.Modes=g.broker.InputModes()
        c.Upload=g.check(m,identity.UploadAttachment)==nil
        c.MaxBytes,c.MaxTurnBytes,c.MaxFiles,c.Lifetime=attachment.MaxBytes,attachment.MaxTurnBytes,attachment.MaxFiles,attachment.Lifetime
    }
    return c,nil
}

func(g *TextService)expireFiles(){
    defer g.wg.Done()
    tick:=time.NewTicker(15*time.Minute);defer tick.Stop()
    for{
        select{
        case <-g.ctx.Done():return
        case now:=<-tick.C:
            g.mu.Lock()
            err:=g.files.Sweep(now.Unix())
            g.mu.Unlock()
            if err!=nil{log.Print("event=attachment-cleanup-failed")}
        }
    }
}

// Called under the service lock. A syntactically valid handle alone does not
// establish that the caller owns an existing session.
func(g *TextService)scope(m sessions.Manager,id string,action identity.Action)(storage.Scope,error){
    var scope storage.Scope
    if err:=g.check(m,identity.ReadSession);err!=nil{return scope,err}
    if err:=g.check(m,action);err!=nil{return scope,err}
    h,err:=m.Text(g.root,id,action);if err!=nil{return scope,err}
    row,err:=h.WithDB(g.db).Read();if err!=nil{return scope,sessions.ErrNotFound}
    if action!=identity.ReadAttachment{
        for _,t:=range row.Turns{if t.Status=="running"{return scope,sessions.ErrTextBusy}}
    }
    return storage.Scope{Owner:m.Owner(),Session:id},nil
}

func(g *TextService)Upload(ctx context.Context,m sessions.Manager,id,key,kind,sum string,body io.Reader,current func(context.Context)bool)(attachment.Metadata,error){
    var empty attachment.Metadata
    if !textKey.MatchString(key)||len(sum)!=64||body==nil||current==nil{return empty,attachment.ErrInvalid}
    caps,err:=g.Capabilities(m);if err!=nil{return empty,err}
    if !caps.Upload{return empty,identity.ErrRevoked}
    if !slices.Contains(caps.Media,kind){return empty,attachment.ErrUnsupported}
    g.mu.Lock()
    scope,err:=g.scope(m,id,identity.UploadAttachment)
    g.mu.Unlock()
    if err!=nil{return empty,err}
    select{case g.transfers<-struct{}{}:defer func(){<-g.transfers}();default:return empty,sessions.ErrLimit}
    data,err:=io.ReadAll(io.LimitReader(body,attachment.MaxBytes+1))
    if err!=nil{return empty,attachment.ErrInvalid}
    if len(data)>attachment.MaxBytes{return empty,attachment.ErrLimit}
    if attachment.Digest(data)!=sum{return empty,attachment.ErrInvalid}
    if err=attachment.Validate(kind,data);err!=nil{return empty,err}
    if ctx.Err()!=nil||!current(ctx){return empty,identity.ErrRevoked}
    g.mu.Lock();defer g.mu.Unlock()
    if _,err=g.scope(m,id,identity.UploadAttachment);err!=nil{return empty,err}
    return g.files.Put(scope,key,kind,sum,data)
}

func(g *TextService)Attachments(m sessions.Manager,id string)([]attachment.Metadata,error){
    g.mu.Lock();defer g.mu.Unlock()
    scope,err:=g.scope(m,id,identity.ReadAttachment);if err!=nil{return nil,err}
    return g.files.List(scope),nil
}

func(g *TextService)Download(m sessions.Manager,id,file string,send func(attachment.File)error)error{
    select{case g.transfers<-struct{}{}:defer func(){<-g.transfers}();default:return sessions.ErrLimit}
    g.mu.Lock()
    scope,err:=g.scope(m,id,identity.ReadAttachment)
    var content attachment.File
    if err==nil{content,err=g.files.Get(scope,file)}
    g.mu.Unlock()
    if err!=nil{return err}
    if err=g.check(m,identity.ReadAttachment);err!=nil{return err}
    return send(content)
}

func(g *TextService)DeleteAttachment(m sessions.Manager,id,file string)error{
    g.mu.Lock();defer g.mu.Unlock()
    scope,err:=g.scope(m,id,identity.DeleteAttachment);if err!=nil{return err}
    return g.files.Delete(scope,file)
}

func(g *TextService)resolveFiles(m sessions.Manager,id string,ids []string)([]attachment.File,error){
    if len(ids)==0{return nil,nil}
    caps,err:=g.Capabilities(m);if err!=nil{return nil,err}
    if !caps.Read{return nil,identity.ErrRevoked}
    scope:=storage.Scope{Owner:m.Owner(),Session:id}
    var out []attachment.File
    total:=0
    for _,ref:=range ids{
        f,err:=g.files.Get(scope,ref);if err!=nil{return nil,err}
        if !slices.Contains(caps.Media,f.MediaType){return nil,attachment.ErrUnsupported}
        total+=f.Size
        if total>attachment.MaxTurnBytes{return nil,attachment.ErrLimit}
        out=append(out,f)
    }
    return out,nil
}
