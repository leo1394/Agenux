package core

import (
    "agenux-cli/internal/attachment"
    "context"
    "encoding/json"
    "os"
    "strings"
    "testing"
    "time"
)

func TestAgentUsageFollowsExecution(t *testing.T){
    root:=t.TempDir()
    if err:=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
    b:=&multiplexBroker{block:make(chan struct{}),started:make(chan struct{})}
    open:=func()*TextService{
        g,err:=OpenTextService("resource",root,b,Limits{HTTPSSlotMode:SlotMultiplexed})
        if err!=nil{t.Fatal(err)}
        return g
    }
    g:=open()
    defer func(){g.Close()}()
    m:=muxSubject("owner")
    first,_:=g.Create(m)
    second,_:=g.Create(m)
    send:=func(sid,grant,text string)string{
        id,err:=g.SubmitShared(m,sid,"same",[]attachment.Part{{Type:"text",Text:text}},muxCurrent,ToolAccess{Client:"client",Thumb:"device",Grant:grant},nil)
        if err!=nil{t.Fatal(err)}
        return id
    }
    one,two:=grantReference("grant-one"),grantReference("grant-two")
    snapshot:=func()AgentStatus{
        s,e:=g.AgentStatus(context.Background(),[]string{one,two})
        if e!=nil{t.Fatal(e)}
        raw,_:=json.Marshal(s)
        if strings.Contains(string(raw),"grant-one")||strings.Contains(string(raw),"private input"){t.Fatal("sensitive data in agent status")}
        return s
    }
    if len(snapshot().Used)!=0{t.Fatal("unused grant attributed")}
    mid:=send(first,"grant-one","block")
    select{case <-b.started:case <-time.After(5*time.Second):t.Fatal("worker did not start")}
    if send(first,"grant-two","block")!=mid{t.Fatal("retry changed identity")}
    send(second,"grant-two","private input")
    s:=snapshot()
    if s.Instance!="codex-main"||s.Free!=0||s.Slots!=1||s.Queued!=1||s.Pending!=2||len(s.Tasks)!=2||len(s.Used)!=1||s.Used[0]!=one{t.Fatal("queue attributed before execution",s)}
    close(b.block)
    muxEvents(t,g,m,first)
    muxEvents(t,g,m,second)
    g.Close()
    g=open()
    s=snapshot()
    if s.Free!=1||s.Pending!=0||len(s.Used)!=2||len(s.Recent)!=1||s.Recent[0].Device!="device"{t.Fatal("usage lost after restart",s)}
    if _,err:=g.db.Exec("UPDATE agent_usage SET seen=0");err!=nil{t.Fatal(err)}
    if s=snapshot();len(s.Recent)!=0||len(s.Used)!=0{t.Fatal("expired usage",s)}
}
