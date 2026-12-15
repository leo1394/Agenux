package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/attachment/storage"
    "slices"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    sessions "agenux-cli/internal/session"
    "context"
    "crypto/sha256"
    "encoding/base64"
    "encoding/json"
    "errors"
    "log"
    "os"
    "path/filepath"
    "strconv"
    "regexp"
    "strings"
    "sync"
    "agenux-cli/internal/store"
    "time"
    "unicode/utf8"
)

// The service gets a bound CLI broker, never a model URL or provider credentials.
type TextBroker interface{
    Binding()(name,id,agent string)
    InputMedia()[]string
    InputModes()map[string]string
    BeginInput(sessions.TextHandle,string,[]attachment.File)(execution.TextInvocation,error)
}

// TextService owns the single writer and the lifetime of accepted messages.
// Transport cancellation only stops delivery. Revocation or shutdown stops execution.
type TextService struct{
    instance Instance
    broker TextBroker
    root string
    lock *os.File
    ctx context.Context
    cancel context.CancelFunc
    mu sync.Mutex
    wg sync.WaitGroup
    limits Limits
    used usage
    files *storage.Store
    media []string
    transfers chan struct{}
    channels map[string]*hostChannel
}

var ErrTextInput=errors.New("invalid text request")
var ErrTextCursor=errors.New("invalid text cursor")
var textKey=regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9._-]{0,127}$`)

func textDigest(parts ...string)string{
    data,_:=json.Marshal(parts)
    sum:=sha256.Sum256(data)
    return base64.RawURLEncoding.EncodeToString(sum[:])
}

func OpenTextService(audience,root string,broker TextBroker,limits Limits)(*TextService,error){
    if limits.validate()!=nil||broker==nil||!filepath.IsAbs(root)||filepath.Clean(root)!=root||root=="/"{return nil,ErrConfig}
    name,id,agent:=broker.Binding()
    if name==""||!identity.ValidPrincipalID(id){return nil,ErrConfig}
    i,err:=ResolveInstance(identity.Consumer,audience,agent);if err!=nil{return nil,err}
    lock,err:=store.LockPrivateDir(root);if err!=nil{return nil,err}
    ctx,cancel:=context.WithCancel(context.Background())
    g:=&TextService{instance:i,broker:broker,root:root,lock:lock,ctx:ctx,cancel:cancel,limits:limits}
    if err=pinTextInstance(root,audience,name,id,agent);err==nil{err=g.loadUsage()}
    if err==nil{err=sessions.RecoverText(root)}
    if err==nil{g.files,err=storage.Open(root)}
    if err!=nil{g.Close();return nil,err}
    g.media=broker.InputMedia()
    g.transfers=make(chan struct{},4)
    g.wg.Add(1)
    go g.expireFiles()
    return g,nil
}

// Called under the state directory lock. A recycled instance name must not
// silently inherit another instance's conversations after a process restart.
func pinTextInstance(root,audience,name,id,agent string)error{
    if name==""||id==""{return ErrConfig}
    path:=filepath.Join(root,"runtime-instance.json")
    type binding struct{Audience,Name,ID,Agent string}
    pin:=binding{audience,name,id,agent}
    var saved binding
    err:=store.ReadJSON(path,16384,&saved)
    if os.IsNotExist(err){return store.SaveJSON(path,pin)}
    if err!=nil||saved!=pin{return ErrConfig}
    return nil
}

func(g *TextService)Instance()Instance{return g.instance}

func(g *TextService)Close(){
    g.mu.Lock();g.cancel();g.mu.Unlock()
    g.wg.Wait()
    g.lock.Close()
}

func(g *TextService)check(m sessions.Manager,action identity.Action)error{
    if g.ctx.Err()!=nil{return sessions.ErrState}
    return g.instance.Check(m,m.Owner(),action)
}

func(g *TextService)Create(m sessions.Manager)(string,error){
    g.mu.Lock();defer g.mu.Unlock()
    if err:=g.check(m,identity.OpenSession);err!=nil{return "",err}
    return m.CreateText(g.root)
}

func(g *TextService)List(m sessions.Manager)([]string,error){
    g.mu.Lock();defer g.mu.Unlock()
    if err:=g.check(m,identity.ReadSession);err!=nil{return nil,err}
    return m.ListText(g.root)
}

func(g *TextService)Claim(account,guest sessions.Manager,id string)error{
    g.mu.Lock();defer g.mu.Unlock()
    if err:=g.check(account,identity.OpenSession);err!=nil{return err}
    if err:=g.check(guest,identity.ReadSession);err!=nil{return err}
    if !account.CanClaim(guest){return identity.ErrRevoked}
    if len(g.files.List(storage.Scope{Owner:guest.Owner(),Session:id}))>0{return sessions.ErrTextBusy}
    return account.ClaimText(g.root,id,guest)
}

func(g *TextService)Submit(m sessions.Manager,id,key,input string,current func(context.Context)bool)(string,error){
    return g.SubmitParts(m,id,key,[]attachment.Part{{Type:"text",Text:input}},current)
}

func(g *TextService)SubmitParts(m sessions.Manager,id,key string,parts []attachment.Part,current func(context.Context)bool)(string,error){
    return g.SubmitShared(m,id,key,parts,current,ToolAccess{},nil)
}

func(g *TextService)SubmitShared(m sessions.Manager,id,key string,parts []attachment.Part,current func(context.Context)bool,a ToolAccess,b *ToolBinding)(string,error){
    input,refs,err:=attachment.Parse(parts)
    if err!=nil||current==nil||!textKey.MatchString(key){return "",ErrTextInput}
    g.mu.Lock();defer g.mu.Unlock()
    if err:=g.check(m,identity.SendText);err!=nil{return "",err}
    handle,err:=m.Text(g.root,id,identity.SendText);if err!=nil{return "",err}
    row,err:=sessions.ReadText(handle.Path());if err!=nil{return "",sessions.ErrNotFound}
    if len(refs)>0&&(g.check(m,identity.ReadAttachment)!=nil||g.check(m,identity.ReadSession)!=nil){return "",identity.ErrRevoked}
    fingerprint:=""
    if b!=nil{
        if !g.supportsTools(m)||!a.valid(b){return "",identity.ErrRevoked}
        raw,_:=json.Marshal(b)
        fingerprint=textDigest(a.Client,a.Grant,a.Thumb,string(raw))
    }
    for _,item:=range row.Turns{
        if item.Key==key{
            if item.ToolBinding!=fingerprint||item.Input!=input||!slices.Equal(item.Attachments,refs){return "",sessions.ErrTextBusy}
            return item.ID,nil
        }
        if item.Status=="running"{return "",sessions.ErrTextBusy}
    }
    if row.Agent!=""&&row.Agent!=g.instance.agent.Type{return "",sessions.ErrState}
    if len(row.Turns)>=200{return "",sessions.ErrLimit}
    message,err:=sessions.NewMessageID();if err!=nil{return "",err}
    files,err:=g.resolveFiles(m,id,refs);if err!=nil{return "",err}
    invocation,err:=g.broker.BeginInput(handle,id,files);if err!=nil{return "",err}
    var channel *hostChannel
    if b!=nil{
        binder,ok:=invocation.(interface{BindHostTools(adapter.HostTools)error})
        channel=&hostChannel{binding:*b,access:a,current:current,stopped:make(chan struct{})}
        if !ok||binder.BindHostTools(channel)!=nil{invocation.Close();return "",identity.ErrUnsupported}
    }
    tenant,app:=m.ConsumerPartition()
    release,err:=g.reserve(tenant,app,m.Owner());if err!=nil{invocation.Close();return "",err}
    row.Turns=append(row.Turns,sessions.TextTurn{ToolBinding:fingerprint,Key:key,ID:message,Input:input,Attachments:refs,Status:"running"})
    if err=sessions.SaveText(handle.Path(),row);err!=nil{release();invocation.Close();return "",err}
    if channel!=nil{
        if g.channels==nil{g.channels=map[string]*hostChannel{}}
        ref:=textDigest(m.Owner(),id,message)
        g.channels[ref]=channel
        original:=release
        release=func(){channel.close();delete(g.channels,ref);original()}
    }
    g.wg.Add(1)
    go func(){
        defer g.wg.Done()
        g.run(invocation,handle,row,current,release,channel)
    }()
    return message,nil
}

func(g *TextService)run(invocation execution.TextInvocation,handle sessions.TextHandle,row sessions.TextSession,current func(context.Context)bool,release func(),channel *hostChannel){
    path:=handle.Path()
    ctx,cancel:=context.WithTimeout(g.ctx,3*time.Minute)
    defer cancel()
    t:=&row.Turns[len(row.Turns)-1]
    status:="error"
    if current(ctx){
        done:=make(chan struct{})
        defer func(){cancel();<-done}()
        go func(){
            defer close(done)
            var stopped <-chan struct{}
            if channel!=nil{stopped=channel.stopped}
            tick:=time.NewTicker(2*time.Second)
            defer tick.Stop()
            for{
                select{
                case <-ctx.Done():return
                case <-stopped:cancel();return
                case <-tick.C:if !current(ctx){cancel();return}
                }
            }
        }()
        total:=0
        last:=time.Now()
        var pending strings.Builder
        flush:=func()error{
            if pending.Len()==0{return nil}
            t.Chunks=appendChunks(t.Chunks,pending.String())
            pending.Reset()
            last=time.Now()
            return sessions.SaveText(path,row)
        }
        bind:=func(agent,model string)error{
            if agent!=g.instance.agent.Type||model==""||row.Agent!=""||row.Model!=""{return sessions.ErrState}
            row.Agent,row.Model=agent,model
            return sessions.SaveText(path,row)
        }
        err:=invocation.Complete(ctx,&row,bind,func(text string)error{
            if ctx.Err()!=nil{return ctx.Err()}
            total+=len(text)
            if total>128<<10{return errors.New("output limit")}
            pending.WriteString(text)
            if time.Since(last)>200*time.Millisecond || pending.Len()>8192{return flush()}
            return nil
        })
        if err==nil && total>0 && ctx.Err()==nil && current(ctx) && flush()==nil{
            t.Output=strings.Join(t.Chunks,"")
            status="done"
        }
    }
    g.mu.Lock()
    defer g.mu.Unlock()
    defer invocation.Close()
    defer release()
    t.Status=status
    if err:=sessions.SaveText(path,row);err!=nil{log.Print("event=consumer-save-failed")}
}

// Keep even escaped JSON lines below the default client scanner limit.
func appendChunks(out []string,text string)[]string{
    for len(text)>8192{
        n:=8192
        for !utf8.RuneStart(text[n]){n--}
        out=append(out,text[:n])
        text=text[n:]
    }
    if text!=""{out=append(out,text)}
    return out
}

type TextEvent struct {
    Cursor string `json:"-"`
    Kind string `json:"-"`
    Message string `json:"message_id"`
    Text string `json:"text"`
}

func textEvents(row sessions.TextSession)[]TextEvent{
    var out []TextEvent
    for _,t:=range row.Turns{
        for n,text:=range t.Chunks{
            out=append(out,TextEvent{textDigest(row.ID,t.ID,strconv.Itoa(n)),"delta",t.ID,text})
        }
        if t.Status=="running"{break}
        out=append(out,TextEvent{textDigest(row.ID,t.ID,t.Status),t.Status,t.ID,""})
    }
    return out
}

type TextCursor struct{
    Last string
    previous os.FileInfo
    delivered string
}

// The cursor is scoped to one authorized conversation. A transfer takes the
// same lock, so reads never follow the conversation to another owner.
func(g *TextService)Events(m sessions.Manager,id string,cursor *TextCursor)([]TextEvent,error){
    g.mu.Lock();defer g.mu.Unlock()
    if err:=g.check(m,identity.ReadSession);err!=nil{return nil,err}
    h,err:=m.Text(g.root,id,identity.ReadSession);if err!=nil{return nil,err}
    if cursor==nil{return nil,ErrTextCursor}
    st,err:=os.Lstat(h.Path());if err!=nil||!st.Mode().IsRegular()||st.Mode().Perm()&0077!=0{return nil,sessions.ErrNotFound}
    old:=cursor.previous
    if old!=nil&&cursor.Last==cursor.delivered&&os.SameFile(st,old)&&st.Size()==old.Size()&&st.ModTime()==old.ModTime(){return nil,nil}
    row,err:=sessions.ReadText(h.Path());if err!=nil{return nil,sessions.ErrNotFound}
    pending:=textEvents(row)
    start:=0
    if cursor.Last!=""{
        for i,e:=range pending{if e.Cursor==cursor.Last{start=i+1;break}}
        if start==0{return nil,ErrTextCursor}
    }
    cursor.previous=st
    if n:=len(pending);n>0{cursor.delivered=pending[n-1].Cursor}else{cursor.delivered=""}
    return pending[start:],nil
}
