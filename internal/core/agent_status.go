package core

import (
    "context"
    "crypto/sha256"
    "encoding/base64"
    "slices"
    "strings"
    "time"
)

const agentHistorySeconds=30*24*3600

func grantReference(id string)string{
    sum:=sha256.Sum256([]byte(id))
    return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Private operator projection. Never include messages, execution credentials,
// raw grant IDs, host tool arguments, or device proofs.
type AgentTask struct{
    ID,Device,State string
    Started int64
}

type AgentDevice struct{
    Device string
    Seen int64
}

type AgentStatus struct{
    Instance string
    Mode SlotMode
    Slots,Free,Queued,Waiting,Pending int
    Drain bool
    Tasks []AgentTask
    Recent []AgentDevice
    Used []string
}

func(g *TextService)agentLoad()AgentStatus{
    g.mu.Lock();defer g.mu.Unlock()
    name,_,_:=g.broker.Binding()
    cfg:=g.limits.Scheduler
    s:=AgentStatus{Instance:name,Mode:g.limits.HTTPSSlotMode,Drain:cfg.Drain,Slots:cfg.Budget.Slots(g.broker.Capacity()),Free:g.pool.FreeSlots(),Pending:len(g.jobs)}
    for _,j:=range g.jobs{
        state:="running"
        if h:=j.channel;h!=nil{
            h.mu.Lock()
            if h.pending!=nil{state="waiting";s.Waiting++}
            h.mu.Unlock()
        }
        if state=="running"&&j.queued.Load(){
            state="queued"
            s.Queued++
        }
        s.Tasks=append(s.Tasks,AgentTask{j.message,j.device,state,j.start.Unix()})
    }
    return s
}

func(g *TextService)AgentStatus(ctx context.Context,refs []string)(AgentStatus,error){
    s:=g.agentLoad()
    slices.SortFunc(s.Tasks,func(a,b AgentTask)int{
        if a.Started!=b.Started{return int(a.Started-b.Started)}
        return strings.Compare(a.ID,b.ID)
    })
    if len(s.Tasks)>100{s.Tasks=s.Tasks[:100]}
    cutoff:=time.Now().Unix()-agentHistorySeconds
    rows,err:=g.db.QueryContext(ctx,"SELECT device,seen FROM agent_usage WHERE seen>=? ORDER BY seen DESC LIMIT 100",cutoff)
    if err!=nil{return s,err}
    defer rows.Close()
    seen:=map[string]bool{}
    for rows.Next(){
        var d AgentDevice
        if err=rows.Scan(&d.Device,&d.Seen);err!=nil{return s,err}
        if !seen[d.Device]&&len(s.Recent)<20{s.Recent=append(s.Recent,d);seen[d.Device]=true}
    }
    if err=rows.Err();err!=nil||len(refs)==0{return s,err}
    args:=[]any{cutoff}
    for _,ref:=range refs{args=append(args,ref)}
    query:="SELECT ref FROM agent_usage WHERE seen>=? AND ref IN (?"+strings.Repeat(",?",len(refs)-1)+")"
    matches,err:=g.db.QueryContext(ctx,query,args...)
    if err!=nil{return s,err}
    defer matches.Close()
    for matches.Next(){
        var ref string
        if err=matches.Scan(&ref);err!=nil{return s,err}
        s.Used=append(s.Used,ref)
    }
    return s,matches.Err()
}
