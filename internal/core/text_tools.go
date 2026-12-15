package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "context"
    "encoding/json"
    "regexp"
    "slices"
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
}
type ToolClaim struct{
    Name string `json:"name"`
    Args json.RawMessage `json:"arguments"`
    Ticket string `json:"ticket"`
    Expires int64 `json:"expires"`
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

func(a ToolAccess)allows(t adapter.HostTool)bool{
    var required string
    switch t.Name{
    case "workspace_list","workspace_search","workspace_read":required="workspace:read"
    case "workspace_create","workspace_apply_patch":required="workspace:write"
    case "workspace_delete":required="workspace:delete"
    case "task_run","task_status","task_cancel","shell_exec":required="shell:run"
    default:return t.Server!="builtin"&&t.Scope=="mcp:invoke"&&slices.Contains(a.Allowed[t.Server],t.Name)
    }
    return t.Server=="builtin"&&t.Scope==required&&slices.Contains(a.Scopes,required)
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
    pending *hostCall
    stopped chan struct{}
    stop sync.Once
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
    var obj map[string]json.RawMessage
    if len(params)>32<<10||json.Unmarshal(params,&obj)!=nil||obj==nil||!h.current(ctx){return "",identity.ErrRevoked}
    var chosen adapter.HostTool
    for _,t:=range h.binding.Tools{if t.Name==name{chosen=t;break}}
    if chosen.Name==""||!h.access.allows(chosen){return "",identity.ErrRevoked}
    call,err:=session.NewMessageID();if err!=nil{return "",err}
    ticket,err:=session.NewMessageID();if err!=nil{return "",err}
    bound,cancel:=context.WithTimeout(ctx,100*time.Second);defer cancel()
    deadline,_:=bound.Deadline()
    pending:=&hostCall{call,ToolClaim{name,params,ticket,deadline.Unix()},chosen,make(chan string,1)}
    h.mu.Lock()
    if h.pending!=nil{h.mu.Unlock();return "",session.ErrTextBusy}
    h.pending=pending
    h.mu.Unlock()
    defer func(){h.mu.Lock();h.pending=nil;h.mu.Unlock()}()
    select{
    case <-bound.Done():return "",bound.Err()
    case <-h.stopped:return "",identity.ErrRevoked
    case result:=<-pending.reply:
        if !h.current(ctx){return "",identity.ErrRevoked}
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
    h:=g.hostChannel(m,a,sid,mid,binding);if h==nil{return nil,identity.ErrRevoked}
    if action=="cancel"&&mid==cid{h.close();return struct{}{},nil}
    h.mu.Lock();defer h.mu.Unlock()
    task:=h.pending
    if task==nil||task.id!=cid||!a.allows(task.tool)||task.claim.Expires<=time.Now().Unix(){return nil,session.ErrNotFound}
    if action=="claim"&&ticket==""&&result==nil{return task.claim,nil}
    if action!="result"||ticket!=task.claim.Ticket||result==nil||len(result.Text)>32<<10{return nil,ErrTextInput}
    raw,err:=json.Marshal(result)
    if err!=nil||len(raw)>64<<10{return nil,ErrTextInput}
    h.pending=nil
    task.reply<-string(raw)
    return struct{}{},nil
}
