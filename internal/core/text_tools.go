package core

import (
    "agenux-cli/internal/consumerstats"
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "context"
    "encoding/json"
    "errors"
    "regexp"
    "slices"
    "strings"
    "sync"
    "time"
)

type ToolBinding struct{
    ID string `json:"id"`
    Tools []adapter.HostTool `json:"tools"`
}
type ToolAccess struct{
    Client,Grant,Thumb string
    Allowed map[string][]string
    Scopes []string
    Granted []string // explicit per-tool decision, empty for chat only
}
type ToolClaim struct{
    Name string `json:"name"`
    Args json.RawMessage `json:"arguments"`
    Ticket string `json:"ticket"`
    Expires int64 `json:"expires"`
    Intent *ToolIntent `json:"intent,omitempty"`
}
type ToolReply struct{
    Text string `json:"text"`
    Error bool `json:"isError"`
}

var hostName=regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
var hostID=regexp.MustCompile(`^[a-zA-Z0-9_-]{32}$`)

func(g *TextService)supportsTools(m session.Manager)bool{
    return g.instance.agent.HasHostTools()&&g.check(m,identity.DiscoverTools)==nil&&g.check(m,identity.InvokeTools)==nil&&g.check(m,identity.ReadSession)==nil&&g.check(m,identity.SendText)==nil
}

// The host supplies schemas and discovers UI targets at runtime. Only the
// built-in names and their exact, independent grants belong to the server.
var builtinToolScopes=map[string]string{
    "workspace_list":"workspace:read","workspace_search":"workspace:read","workspace_read":"workspace:read",
    "workspace_create":"workspace:write","workspace_apply_patch":"workspace:write",
    "workspace_delete":"workspace:delete",
    "task_run":"shell:run","task_status":"shell:run","task_cancel":"shell:run","shell_exec":"shell:run",
    "app_inspect":"app:inspect","app_wait":"app:inspect",
    "app_execute":"app:execute","app_snapshot":"app:snapshot",
}

func IsBuiltinScope(scope string)bool{
    for _,required:=range builtinToolScopes{if required==scope{return true}}
    return false
}

func ValidToolExtensions(allowed map[string][]string)bool{
    count:=0
    for server,names:=range allowed{
        if !hostName.MatchString(server)||strings.EqualFold(server,"builtin")||len(names)==0{return false}
        count+=len(names)
        if count>48{return false}
        for i,name:=range names{
            if !hostName.MatchString(name)||builtinToolScopes[strings.ToLower(name)]!=""||slices.Index(names,name)!=i{return false}
        }
    }
    return true
}

// The private Console decision can only narrow existing scopes and extension
// permissions. Two built-ins may share a scope without sharing a grant.
func(a ToolAccess)ValidGrant()bool{
    if !ValidToolExtensions(a.Allowed){return false}
    if a.Granted==nil||len(a.Granted)>48{return false}
    enabled:=len(a.Granted)>0
    if slices.Contains(a.Scopes,"mcp:discover")!=enabled||slices.Contains(a.Scopes,"mcp:invoke")!=enabled{return false}
    used:=map[string]bool{}
    extensions:=0
    for i,key:=range a.Granted{
        server,name,ok:=strings.Cut(key,"/")
        if !ok||slices.Index(a.Granted,key)!=i{return false}
        if server=="builtin"{
            scope:=builtinToolScopes[name]
            if scope==""||!slices.Contains(a.Scopes,scope){return false}
            used[scope]=true
        }else{
            if !slices.Contains(a.Allowed[server],name){return false}
            extensions++
        }
    }
    for _,scope:=range a.Scopes{if IsBuiltinScope(scope)&&!used[scope]{return false}}
    for _,names:=range a.Allowed{extensions-=len(names)}
    return extensions==0
}

func(a ToolAccess)allows(t adapter.HostTool)bool{
    if !slices.Contains(a.Granted,t.Server+"/"+t.Name){return false}
    name:=strings.ToLower(t.Name)
    if required:=builtinToolScopes[name];required!=""{
        return t.Server=="builtin"&&t.Name==name&&t.Scope==required&&slices.Contains(a.Scopes,required)
    }
    return !strings.EqualFold(t.Server,"builtin")&&t.Scope=="mcp:invoke"&&slices.Contains(a.Allowed[t.Server],t.Name)
}

func(a ToolAccess)valid(b *ToolBinding)bool{
    if a.Client==""||a.Grant==""||a.Thumb==""||!hostID.MatchString(b.ID)||len(b.Tools)==0||len(b.Tools)>48{return false}
    seen:=map[string]bool{}
    for _,t:=range b.Tools{
        var schema struct{Type string}
        if !hostName.MatchString(t.Server)||!hostName.MatchString(t.Name)||seen[t.Name]||!a.allows(t)||
            len(t.Description)>2048||len(t.Schema)>16384||json.Unmarshal(t.Schema,&schema)!=nil||schema.Type!="object"{return false}
        seen[t.Name]=true
    }
    raw,err:=json.Marshal(b)
    return err==nil&&len(raw)<=52<<10
}

type hostChannel struct{
    binding ToolBinding
    access ToolAccess
    current func(context.Context)bool
    mu sync.Mutex
    calling sync.Mutex
    intent *turnIntent
    job *textJob
    step *adapter.HostStep
    staged *hostCall
    pending *hostCall
    failure string
    stopped chan struct{}
    stop sync.Once
}
var errHostTool=errors.New("host tool failed or was denied")

func(h *hostChannel)HostFailure(err error){
    h.mu.Lock();defer h.mu.Unlock()
    if h.failure!=""{return}
    switch{
    case errors.Is(err,adapter.ErrHostBudget):h.failure="tool_limit"
    case errors.Is(err,errHostTool),errors.Is(err,adapter.ErrHostSnapshot):h.failure="tool_failed"
    case errors.Is(err,context.DeadlineExceeded):h.failure="timeout"
    case errors.Is(err,context.Canceled),errors.Is(err,identity.ErrRevoked):h.failure="interrupted"
    default:h.failure="model_failed"
    }
}

func(h *hostChannel)failureCode()string{
    h.mu.Lock();defer h.mu.Unlock()
    return h.failure
}

type hostCall struct{
    id string
    claim ToolClaim
    tool adapter.HostTool
    reply chan string
}
func(h *hostChannel)Catalog()[]adapter.HostTool{return h.binding.Tools}
func(h *hostChannel)close(){h.stop.Do(func(){close(h.stopped)})}
func(h *hostChannel)Call(ctx context.Context,name string,params json.RawMessage)(string,error){
    return h.CallReviewed(ctx,name,params,nil)
}
func(h *hostChannel)CallReviewed(ctx context.Context,name string,params json.RawMessage,judge adapter.IntentReview)(string,error){
    if !h.calling.TryLock(){return "",session.ErrTextBusy}
    defer h.calling.Unlock()
    params=slices.Clone(params)
    var obj map[string]json.RawMessage
    if ctx.Err()!=nil||len(params)>32<<10||json.Unmarshal(params,&obj)!=nil||obj==nil||!h.current(ctx){return "",identity.ErrRevoked}
    var chosen adapter.HostTool
    for _,t:=range h.binding.Tools{if t.Name==name{chosen=t;break}}
    if chosen.Name==""||!h.access.allows(chosen){return "",identity.ErrRevoked}
    call,err:=session.NewMessageID();if err!=nil{return "",err}
    ticket,err:=session.NewMessageID();if err!=nil{return "",err}
    intent:=h.intent.review(ctx,chosen,params,call,judge)
    if ctx.Err()!=nil||intent!=nil&&!h.current(ctx){return "",identity.ErrRevoked}
    select{case <-h.stopped:return "",identity.ErrRevoked;default:}
    // Leave reply time beyond the SDK's 90-second call budget. The parent
    // turn deadline still caps the aggregate time for all calls.
    bound,cancel:=context.WithTimeout(ctx,100*time.Second);defer cancel()
    deadline,_:=bound.Deadline()
    pending:=&hostCall{call,ToolClaim{name,params,ticket,deadline.Unix(),intent},chosen,make(chan string,1)}
    if h.step!=nil{
        h.staged=pending
        return "",adapter.ErrSuspended
    }
    h.mu.Lock()
    if h.pending!=nil{h.mu.Unlock();return "",session.ErrTextBusy}
    h.pending=pending
    h.mu.Unlock()
    if h.job!=nil{h.job.signal()}
    start:=time.Now()
    consumerstats.Waiting.Add(1)
    defer func(){consumerstats.Waiting.Add(-1);consumerstats.ToolTime.Observe(time.Since(start));h.mu.Lock();h.pending=nil;h.mu.Unlock()}()
    select{
    case <-bound.Done():return "",bound.Err()
    case <-h.stopped:return "",identity.ErrRevoked
    case result,ok:=<-pending.reply:
        if bound.Err()!=nil||!h.current(ctx){return "",identity.ErrRevoked}
        // A successful HTTP acknowledgement is not a successful tool action.
        // Stop the turn before a dependent operation or a false success reply.
        if !ok{return "",errHostTool}
        if h.intent!=nil{h.intent.observe(chosen,obj,result)}
        return result,nil
    }
}

func(g *TextService)hostChannel(m session.Manager,a ToolAccess,sid,mid,binding string)*hostChannel{
    if !g.supportsTools(m){return nil}
    h:=g.channels[textDigest(m.Owner(),sid,mid)]
    if h==nil||h.binding.ID!=binding||a.Client!=h.access.Client||a.Thumb!=h.access.Thumb||a.Grant!=h.access.Grant{return nil}
    select{case <-h.stopped:return nil;default:return h}
}

func(g *TextService)PendingTool(m session.Manager,a ToolAccess,sid,mid,binding string)string{
    g.mu.Lock();defer g.mu.Unlock()
    h:=g.hostChannel(m,a,sid,mid,binding);if h==nil{return ""}
    h.mu.Lock();defer h.mu.Unlock()
    if h.pending==nil||!a.allows(h.pending.tool)||h.pending.claim.Expires<=time.Now().Unix(){return ""}
    return h.pending.id
}

func(g *TextService)ToolAction(m session.Manager,a ToolAccess,sid,mid,binding,cid,action,ticket string,result *ToolReply)(any,error){
    g.mu.Lock();defer g.mu.Unlock()
    if g.db!=nil&&action=="result"&&result!=nil{
        if found,err:=g.replayed(m,a,sid,mid,binding,cid,ticket,result);found||err!=nil{return struct{}{},err}
    }
    h:=g.hostChannel(m,a,sid,mid,binding);if h==nil{return nil,identity.ErrRevoked}
    if action=="cancel"&&mid==cid{h.close();if h.job!=nil{h.job.cancel()};return struct{}{},nil}
    h.mu.Lock();defer h.mu.Unlock()
    task:=h.pending
    if task==nil||task.id!=cid||!a.allows(task.tool)||task.claim.Expires<=time.Now().Unix(){return nil,session.ErrNotFound}
    if action=="claim"&&ticket==""&&result==nil{
        claim:=task.claim
        claim.Args=slices.Clone(claim.Args)
        if claim.Intent!=nil{copy:=*claim.Intent;claim.Intent=&copy}
        return claim,nil
    }
    if action!="result"||ticket!=task.claim.Ticket||result==nil{return nil,ErrTextInput}
    limit:=64<<10
    if task.tool.Server=="builtin"&&task.tool.Name=="app_snapshot"&&!result.Error{
        if !adapter.SnapshotSizeOK(result.Text){return nil,ErrTextInput}
        limit=adapter.MaxSnapshotReply
    }else if len(result.Text)>32<<10{return nil,ErrTextInput}
    raw,err:=json.Marshal(result)
    if err!=nil||len(raw)>limit{return nil,ErrTextInput}
    if h.step!=nil{
        if err=h.job.acknowledge(mid,task,raw);err!=nil{return nil,err}
    }
    h.pending=nil
    if result.Error{
        // Keep only the exact code on the authenticated turn. Closing the
        // reply still aborts the batch without passing host errors to the model.
        if h.failure==""&&task.tool.Server=="builtin"&&task.tool.Name=="workspace_search"&&searchFailureMessages[result.Text]!=""{
            h.failure=result.Text
        }
        close(task.reply)
    }else{task.reply<-string(raw)}
    return struct{}{},nil
}
