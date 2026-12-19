package core

import (
    "agenux-cli/internal/consumerstats"
    "agenux-cli/internal/scheduler"
    "database/sql"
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
    "strconv"
    "path/filepath"
    "regexp"
    "strings"
    "sync"
    "agenux-cli/internal/store"
    "time"
    "unicode/utf8"
)

// The service gets a bound CLI broker, never a model URL or provider credentials.
type TextBroker interface{
    Capacity()int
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
    running map[string]int
    files *storage.Store
    media []string
    transfers chan struct{}
    channels map[string]*hostChannel
    db *sql.DB
    pool *scheduler.Pool
    jobs map[string]*textJob
    pending,pendingBytes int
    partitionBytes map[string]int
    watchers map[string]*subscription
    authMu sync.Mutex
    authChanged chan struct{}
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
    if limits.HTTPSSlotMode==""{limits.HTTPSSlotMode=SlotExclusive}
    if limits.Scheduler==nil{
        limits.Scheduler=&Schedule{MaxPending:256,MaxPendingBytes:128<<20,QueueSeconds:30,SuspendOnToolWait:true}
    }
    ctx,cancel:=context.WithCancel(context.Background())
    g:=&TextService{instance:i,broker:broker,root:root,lock:lock,ctx:ctx,cancel:cancel,limits:limits}
    err=pinTextInstance(root,audience,name,id,agent)
    if err==nil{
        capacity:=broker.Capacity()
        if capacity<1||capacity>256||limits.Scheduler.Budget.Slots(capacity)<1{g.Close();return nil,ErrConfig}
        g.running=map[string]int{}
        g.jobs=map[string]*textJob{}
        g.partitionBytes=map[string]int{}
        g.pool=scheduler.New(capacity,limits.Scheduler.Budget)
        g.channels=map[string]*hostChannel{}
        g.watchers=map[string]*subscription{}
    }
    if err==nil{err=g.openConversations()}
    if err==nil{g.files,err=storage.Open(root)}
    if err!=nil{g.Close();return nil,err}
    g.media=broker.InputMedia()
    g.transfers=make(chan struct{},4)
    g.wg.Add(1)
    go g.expireFiles()
    go consumerstats.Report(g.ctx)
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

// The transport owns the private Console protocol. Core only receives
// invalidations, never a decision or credential, and rechecks live.
func(g *TextService)ObserveAuthorization(watch func(context.Context,func())){
    g.authMu.Lock();defer g.authMu.Unlock()
    if g.authChanged!=nil||g.ctx.Err()!=nil{return}
    g.authChanged=make(chan struct{})
    g.wg.Add(1)
    go func(){
        defer g.wg.Done()
        watch(g.ctx,func(){
            g.authMu.Lock();defer g.authMu.Unlock()
            close(g.authChanged)
            g.authChanged=make(chan struct{})
        })
    }()
}

func(g *TextService)AuthorizationChanges()<-chan struct{}{
    g.authMu.Lock();defer g.authMu.Unlock()
    return g.authChanged
}

func(g *TextService)Close(){
    g.mu.Lock();g.cancel()
    for path:=range g.watchers{g.notify(path)}
    g.mu.Unlock()
    g.wg.Wait()
    if g.db!=nil{g.db.Close()}
    g.lock.Close()
}

func(g *TextService)check(m sessions.Manager,action identity.Action)error{
    if g.ctx.Err()!=nil{return sessions.ErrState}
    return g.instance.Check(m,m.Owner(),action)
}

func(g *TextService)Create(m sessions.Manager)(string,error){
    g.mu.Lock();defer g.mu.Unlock()
    if err:=g.check(m,identity.OpenSession);err!=nil{return "",err}
    return g.newConversation(m)
}

func(g *TextService)List(m sessions.Manager)([]string,error){
    g.mu.Lock();defer g.mu.Unlock()
    if err:=g.check(m,identity.ReadSession);err!=nil{return nil,err}
    return g.conversations(m)
}

func(g *TextService)Claim(account,guest sessions.Manager,id string)error{
    g.mu.Lock();defer g.mu.Unlock()
    if err:=g.check(account,identity.OpenSession);err!=nil{return err}
    if err:=g.check(guest,identity.ReadSession);err!=nil{return err}
    if !account.CanClaim(guest){return identity.ErrRevoked}
    if len(g.files.List(storage.Scope{Owner:guest.Owner(),Session:id}))>0{return sessions.ErrTextBusy}
    return g.transfer(account,guest,id)
}

func(g *TextService)Submit(m sessions.Manager,id,key,input string,current func(context.Context)bool)(string,error){
    return g.SubmitParts(m,id,key,[]attachment.Part{{Type:"text",Text:input}},current)
}

func(g *TextService)SubmitParts(m sessions.Manager,id,key string,parts []attachment.Part,current func(context.Context)bool)(string,error){
    return g.SubmitShared(m,id,key,parts,current,ToolAccess{},nil)
}

func(g *TextService)SubmitShared(m sessions.Manager,id,key string,parts []attachment.Part,current func(context.Context)bool,a ToolAccess,b *ToolBinding)(string,error){
    return g.SubmitWithContext(m,id,key,parts,current,a,b,nil)
}

func(g *TextService)SubmitWithContext(m sessions.Manager,id,key string,parts []attachment.Part,current func(context.Context)bool,a ToolAccess,b *ToolBinding,rawPage json.RawMessage)(string,error){
    page,err:=pageSnapshot(rawPage)
    if err!=nil{return "",ErrTextInput}
    digest:=""
    if page!=""{digest=textDigest(id,key,page)}
    input,refs,err:=attachment.Parse(parts)
    if err!=nil||current==nil||!textKey.MatchString(key){return "",ErrTextInput}
    g.mu.Lock();defer g.mu.Unlock()
    if err:=g.check(m,identity.SendText);err!=nil{return "",err}
    handle,err:=m.Text(g.root,id,identity.SendText);if err!=nil{return "",err}
    handle=handle.WithDB(g.db)
    row,count,err:=g.admissionHistory(m.Owner(),id,key)
    if err!=nil{return "",err}
    if len(refs)>0&&(g.check(m,identity.ReadAttachment)!=nil||g.check(m,identity.ReadSession)!=nil){return "",identity.ErrRevoked}
    fingerprint:=""
    if b!=nil{
        if !g.supportsTools(m)||!a.valid(b){return "",identity.ErrRevoked}
        raw,_:=json.Marshal(b)
        fingerprint=textDigest(a.Client,a.Grant,a.Thumb,string(raw))
    }
    for _,item:=range row.Turns{
        if item.Key==key{
            if item.PageDigest!=digest||item.ToolBinding!=fingerprint||item.Input!=input||!slices.Equal(item.Attachments,refs){return "",sessions.ErrTextBusy}
            return item.ID,nil
        }
        if item.Status=="running"{return "",sessions.ErrTextBusy}
    }
    if row.Agent!=""&&row.Agent!=g.instance.agent.Type{return "",sessions.ErrState}
    if count>=200{return "",sessions.ErrLimit}
    message,err:=sessions.NewMessageID();if err!=nil{return "",err}
    if _,err=g.resolveFiles(m,id,refs);err!=nil{return "",err}
    turn:=sessions.TextTurn{PageDigest:digest,ToolBinding:fingerprint,Key:key,ID:message,Input:input,Attachments:refs,Status:"running",
        IntentPartition:a.intentPartition(),Submitted:time.Now().Unix()}
    return g.admit(m,handle,row,count,turn,current,a,b,page)
}

func(g *TextService)run(job *textJob,row sessions.TextSession,release func()){
    start,current,channel:=job.start,job.current,job.channel
    ctx,cancel:=context.WithDeadline(job.ctx,start.Add(3*time.Minute))
    defer cancel()
    t:=&row.Turns[len(row.Turns)-1]
    status:="error"
    failure:="interrupted"
    changed:=g.AuthorizationChanges()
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
                case <-changed:
                    changed=g.AuthorizationChanges()
                    if !current(ctx){cancel();return}
                case <-tick.C:if !current(ctx){cancel();return}
                }
            }
        }()
        total:=0
        last:=time.Now()
        var pending strings.Builder
        save:=func()error{
            g.mu.Lock();defer g.mu.Unlock()
            return g.saveStep(row,job)
        }
        flush:=func()error{
            if pending.Len()==0{return nil}
            t.Chunks=appendChunks(t.Chunks,pending.String())
            pending.Reset()
            last=time.Now()
            return save()
        }
        bind:=func(agent,model string)error{
            if agent!=g.instance.agent.Type||model==""||row.Agent!=""||row.Model!=""{return sessions.ErrState}
            row.Agent,row.Model=agent,model
            return save()
        }
        err:=job.Complete(ctx,&row,bind,func(text string)error{
            if ctx.Err()!=nil{return ctx.Err()}
            if total==0&&text!=""{consumerstats.FirstOutput.Observe(time.Since(start))}
            total+=len(text)
            if total>128<<10{return errors.New("output limit")}
            pending.WriteString(text)
            if time.Since(last)>200*time.Millisecond || pending.Len()>8192{return flush()}
            return nil
        })
        failure=""
        if channel!=nil{failure=channel.failureCode()}
        if failure=="" && err==nil && total>0 && ctx.Err()==nil && current(ctx) && flush()==nil{
            t.Output=strings.Join(t.Chunks,"")
            status="done"
        }else if failure==""{
            switch{
            case errors.Is(ctx.Err(),context.DeadlineExceeded),errors.Is(err,context.DeadlineExceeded):failure="timeout"
            case ctx.Err()!=nil,errors.Is(err,context.Canceled),errors.Is(err,identity.ErrRevoked),err==nil&&total>0:failure="interrupted"
            default:failure="turn_failed"
            }
        }
    }
    g.mu.Lock()
    defer g.mu.Unlock()
    defer job.Close()
    defer release()
    if job.ctx.Err()!=nil&&status=="done"{status,failure,t.Output="error","interrupted",""}
    t.Status=status
    t.Failure=failure
    err:=g.saveStep(row,job)
    if err!=nil{log.Print("event=consumer-save-failed");g.cancel()}
    if status=="done"&&err==nil{consumerstats.Completed.Add(1)}else{consumerstats.Failed.Add(1)}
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

// This closed set is also the allowlist for errors from builtin/workspace_search.
var searchFailureMessages=map[string]string{
    "search_invalid_arguments":"[search_invalid_arguments] 工作区搜索参数无效，请检查查询内容和相对目录。",
    "search_invalid_cursor":"[search_invalid_cursor] 搜索续页凭据无效，请从第一页重新搜索。",
    "search_timeout":"[search_timeout] 工作区搜索超时，请缩小搜索范围。",
    "search_cancelled":"[search_cancelled] 工作区搜索已取消。",
    "search_access_denied":"[search_access_denied] 无权访问指定的工作区目录。",
    "search_approval_denied":"[search_approval_denied] 宿主未批准本次工作区搜索。",
    "search_user_denied":"[search_user_denied] 用户已拒绝本次工作区搜索。",
    "search_failed":"[search_failed] 工作区搜索失败。",
}

// Never interpolate exception details, provider output or stored data into
// the SSE error. Older or interrupted turns have no persisted failure code.
func textFailure(code string)string{
    const check=" 请先核实当前状态，避免重复执行。"
    if message,ok:=searchFailureMessages[code];ok{return message+" 后续操作已停止。"}
    switch code{
    case "unknown_outcome":return "[unknown_outcome] 未收到宿主操作回执，结果未知。"+check
    case "tool_limit":return "[tool_limit] 已达到本轮工具调用上限，无法确认最终结果。"+check
    case "tool_failed":return "[tool_failed] 工具执行失败或未获批准，后续操作已停止。"+check
    case "timeout":return "[timeout] 等待操作结果超时。"+check
    case "interrupted":return "[interrupted] 请求已中断或授权失效。"+check
    case "model_failed":return "[model_failed] 未能取得有效的模型回复。"+check
    default:return "[turn_failed] 本轮未完成。"+check
    }
}

func textEvents(row sessions.TextSession)[]TextEvent{
    var out []TextEvent
    for _,t:=range row.Turns{
        for n,text:=range t.Chunks{
            out=append(out,TextEvent{textDigest(row.ID,t.ID,strconv.Itoa(n)),"delta",t.ID,text})
        }
        if t.Status=="running"{break}
        text:=""
        if t.Status=="error"{text=textFailure(t.Failure)}
        out=append(out,TextEvent{textDigest(row.ID,t.ID,t.Status),t.Status,t.ID,text})
    }
    return out
}

type TextCursor struct{Last string}

// The cursor is scoped to one authorized conversation. A transfer takes the
// same lock, so reads never follow the conversation to another owner.
func(g *TextService)Events(m sessions.Manager,id string,cursor *TextCursor)([]TextEvent,error){
    g.mu.Lock();defer g.mu.Unlock()
    if err:=g.check(m,identity.ReadSession);err!=nil{return nil,err}
    if _,err:=m.Text(g.root,id,identity.ReadSession);err!=nil{return nil,err}
    if cursor==nil{return nil,ErrTextCursor}
    return readEvents(g.db,m.Owner(),id,cursor.Last,64)
}
