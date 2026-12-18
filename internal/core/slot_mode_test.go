package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "context"
    "encoding/json"
    "os"
    "testing"
    "time"
)

func TestSuspendPolicyUsesAdapterCapabilities(t *testing.T){
    cfg:=&Schedule{SuspendOnToolWait:true}
    g:=&TextService{ctx:context.Background(),limits:Limits{HTTPSSlotMode:SlotMultiplexed,Scheduler:cfg}}
    g.instance.agent=adapter.Lookup("codex")
    if !g.SuspendOnToolWait(){t.Fatal("suspension not enabled")}
    cfg.SuspendOnToolWait=false
    if g.SuspendOnToolWait(){t.Fatal("explicit disable ignored")}
    cfg.SuspendOnToolWait=true
    if !g.SuspendOnToolWait(){t.Fatal("generic flag ignored")}
    g.limits.HTTPSSlotMode=SlotExclusive
    if g.SuspendOnToolWait(){t.Fatal("exclusive turn may not release a slot")}
    g.limits.HTTPSSlotMode=SlotMultiplexed
    for _,kind:=range adapter.SystemTypes(){
        instance,err:=ResolveInstance(identity.Consumer,"resource",kind)
        if err!=nil{t.Fatal(err)}
        g.instance=instance
        caps,err:=g.Capabilities(muxSubject("test"))
        if err!=nil||caps.ClientTools!=(kind=="codex"){t.Fatal("host tools",kind,err)}
        if g.SuspendOnToolWait()!=(kind=="codex"){t.Fatal(kind)}
    }
}

func TestSlotModesAreServerOwned(t *testing.T){
    for _,mode:=range []SlotMode{"",SlotExclusive,SlotMultiplexed}{
        if !(Config{A2XSlotMode:mode}).ValidA2XSlots(){t.Fatal(mode)}
        if (Limits{HTTPSSlotMode:mode}).validate()!=nil{t.Fatal(mode)}
    }
    for _,cfg:=range []Config{{A2XSlotMode:"client"},{A2XMaxSlots:-1},{A2XMaxSlots:129},{A2XSlotMode:SlotMultiplexed,A2XMaxSlots:33}}{
        if cfg.ValidA2XSlots(){t.Fatal("invalid A2X policy accepted",cfg)}
    }
    if (Limits{HTTPSSlotMode:"client"}).validate()==nil{t.Fatal("invalid HTTPS policy accepted")}
}

func TestExclusiveA2XReservesUntilDisconnect(t *testing.T){
    previous,_:=fixture(t)
    cfg:=previous.config
    previous.Close()
    cfg.A2XSlotMode,cfg.A2XMaxSlots=SlotExclusive,1
    s,err:=OpenCandidate(cfg);if err!=nil{t.Fatal(err)}
    defer s.Close()
    a,done:=connect(t,s,context.Background())
    initialized(t,rpc(a))
    _,refused:=connect(t,s,context.Background())
    select{case err=<-refused:if err!=ErrCapacity{t.Fatal(err)};case <-time.After(3*time.Second):t.Fatal("idle peer did not reserve capacity")}
    a.Close()
    select{case <-done:case <-time.After(3*time.Second):t.Fatal("connection not released")}
    c,_:=connect(t,s,context.Background())
    initialized(t,rpc(c))
}

func TestMultiplexedA2XPTYAndRPC(t *testing.T){
    s,_:=terminalFixture(t)
    s.config.A2XSlotMode,s.config.A2XMaxSlots=SlotMultiplexed,1
    s.configureA2XSlots()
    entered:=make(chan struct{},1)
    s.nativeTurn=func(ctx context.Context,p identity.Principal,sid string,request adapter.TurnRequest,tool func(context.Context,execution.ToolRequest)(execution.ToolResult,error),delta func(string,string)error)(adapter.TurnResult,error){
        entered<-struct{}{}
        return adapter.TurnResult{Text:"answer"},nil
    }
    first,done:=connect(t,s,context.Background())
    second,_:=connect(t,s,context.Background())
    a,b:=rpc(first),rpc(second)
    now:=time.Now()
    authenticated(t,a,now)
    authenticated(t,b,now.Add(30*time.Second))
    open:=func(c *rpcClient,params map[string]any)string{
        var row struct{SessionID string}
        if json.Unmarshal(c.call(t,"session.open",params)["result"],&row)!=nil||row.SessionID==""{t.Fatal("cannot open session")}
        return row.SessionID
    }
    id:=open(a,map[string]any{"exclusive":true})
    other:=open(b,map[string]any{})
    if len(s.nativeSlots)!=0{t.Fatal("session ownership changed slot mode")}
    launch:=func(c *rpcClient,sid string)map[string]json.RawMessage{
        return c.call(t,"terminal.open",map[string]any{"sessionId":sid,"cols":80,"rows":24,"mode":"view"})
    }
    if result:=launch(a,id);result["error"]!=nil{t.Fatal(string(result["error"]))}
    first.Close()
    select{case <-done:case <-time.After(3*time.Second):t.Fatal("disconnect hung")}
    if got:=errorMessage(t,launch(b,other));got!="Session busy"{t.Fatal("detached PTY lost reservation",got)}
    if got:=errorMessage(t,b.call(t,"task.send",map[string]any{"sessionId":other,"text":"hello","A2XSlotMode":"exclusive"}));got!="INVALID_TERMINAL_PARAMS"{t.Fatal("accepted client slot policy",got)}
    b.call(t,"session.resume",map[string]any{"sessionId":id})
    if result:=launch(b,id);result["error"]!=nil{t.Fatal("reattach consumed a second slot",string(result["error"]))}
    if got:=errorMessage(t,b.call(t,"session.stop",map[string]any{"sessionId":id}));got==""{t.Fatal("observer stopped exclusive terminal")}
    s.terminals.mu.Lock()
    for _,job:=range s.terminals.jobs{
        ctx,cancel:=context.WithTimeout(context.Background(),time.Second)
        job.Shutdown(ctx);cancel()
    }
    s.terminals.mu.Unlock()
    b.call(t,"session.resume",map[string]any{"sessionId":other})
    if r:=b.call(t,"task.send",map[string]any{"sessionId":other,"text":"hello"});r["error"]!=nil{t.Fatal(string(r["error"]))}
    if len(entered)!=1||len(s.nativeSlots)!=0{t.Fatal("RPC did not reuse and return the slot")}
}

func TestHTTPSExclusiveHoldsMCPAndSwitchesWithoutLosingHistory(t *testing.T){
    root:=t.TempDir()
    if err:=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
    broker:=&multiplexBroker{}
    cfg:=&Schedule{MaxPending:4,MaxPendingBytes:4<<20,QueueSeconds:5,SuspendOnToolWait:true}
    open:=func(l Limits)*TextService{
        g,err:=OpenTextService("resource",root,broker,l);if err!=nil{t.Fatal(err)}
        return g
    }
    g:=open(Limits{HTTPSSlotMode:SlotMultiplexed,Scheduler:cfg})
    defer func(){g.Close()}()
    a,b:=muxSubject("a"),muxSubject("b")
    id,_:=g.Create(a)
    other,_:=g.Create(b)
    g.Close()
    g=open(Limits{HTTPSSlotMode:SlotExclusive,Scheduler:cfg})
    access:=ToolAccess{Client:"app",Grant:"grant",Thumb:"key",Granted:[]string{"builtin/workspace_read"},Scopes:[]string{"mcp:discover","mcp:invoke","workspace:read"}}
    binding,_:=session.NewMessageID()
    tools:=&ToolBinding{ID:binding,Tools:[]adapter.HostTool{{Name:"workspace_read",Server:"builtin",Scope:"workspace:read",Schema:json.RawMessage(`{"type":"object"}`)}}}
    submit:=func()(string,error){return g.SubmitShared(a,id,"key",[]attachment.Part{{Type:"text",Text:"alpha"}},muxCurrent,access,tools)}
    mid,err:=submit();if err!=nil{t.Fatal(err)}
    timeout:=time.After(3*time.Second)
    var call string
    for call==""{
        changed,stop:=g.Watch(a,id)
        call=g.PendingTool(a,access,id,mid,binding)
        if call==""{select{case <-changed:case <-timeout:stop();t.Fatal("no tool request")}}
        stop()
    }
    if broker.live.Load()!=1{t.Fatal("exclusive turn suspended")}
    if retry,e:=submit();retry!=mid||e!=nil{t.Fatal("idempotency failed under saturation",e)}
    if _,err=g.Submit(b,other,"second","beta",muxCurrent);err!=session.ErrLimit{t.Fatal("queued despite exclusive mode",err)}
    raw,err:=g.ToolAction(a,access,id,mid,binding,call,"claim","",nil);if err!=nil{t.Fatal(err)}
    if _,err=g.ToolAction(a,access,id,mid,binding,call,"result",raw.(ToolClaim).Ticket,&ToolReply{Text:"alpha-data"});err!=nil{t.Fatal(err)}
    if events:=muxEvents(t,g,a,id);len(events)!=2||events[0].Text!="alpha-ok"{t.Fatal(events)}
    if _,err=g.Submit(b,other,"second","beta",muxCurrent);err!=nil{t.Fatal(err)}
    muxEvents(t,g,b,other)
    g.Close()
    g=open(Limits{HTTPSSlotMode:SlotMultiplexed})
    if got:=muxEvents(t,g,a,id);got[0].Message!=mid{t.Fatal("lost migrated history")}
    g.Close()
    g=open(Limits{HTTPSSlotMode:SlotExclusive})
    if got:=muxEvents(t,g,b,other);got[0].Text!="beta"{t.Fatal("reverted to stale JSON")}
}

func TestMultiplexedA2XWaitCancellation(t *testing.T){
    s:=&Server{config:Config{A2XSlotMode:SlotMultiplexed,A2XMaxSlots:1}}
    s.configureA2XSlots()
    if !s.tryNativeSlot(){t.Fatal("initial allocation")}
    ctx,cancel:=context.WithCancel(context.Background())
    done:=make(chan error,1)
    go func(){done<-s.waitNativeSlot(ctx)}()
    cancel()
    select{
    case err:=<-done:if err!=context.Canceled{t.Fatal(err)}
    case <-time.After(time.Second):t.Fatal("queued turn ignored cancellation")
    }
    if s.tryNativeSlot(){t.Fatal("cancel released another job")}
    s.releaseNativeSlot()
    if !s.tryNativeSlot(){t.Fatal("slot leaked")}
    s.releaseNativeSlot()
}
