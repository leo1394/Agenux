package consumerhttp

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/core"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/session"
    "context"
    "encoding/json"
    "net/http"
    "net/http/httptest"
    "os"
    "sync/atomic"
    "testing"
    "time"
)

type revokeBroker struct{
    grantBroker
    started,release chan struct{}
}
func(b *revokeBroker)Capacity()int{return 1}
func(b *revokeBroker)Revision()string{return "test"}
func(b *revokeBroker)BeginInput(session.TextHandle,string,[]attachment.File)(execution.TextInvocation,error){
    b.calls.Add(1)
    return b,nil
}
func(b *revokeBroker)Complete(ctx context.Context,row *session.TextSession,bind func(string,string)error,emit func(string)error)error{
    if err:=bind("codex",adapter.AstraBaseline);err!=nil{return err}
    switch row.Turns[0].Input{
    case "block":
        close(b.started)
        select{case <-b.release:case <-ctx.Done():return ctx.Err()}
    case "tool":
        _,err:=b.tools.Call(ctx,"guard_usage",json.RawMessage(`{}`))
        if err==adapter.ErrSuspended{
            // Stand in for the adapter's serialized continuation, never an empty checkpoint.
            adapter.Continuation(b.tools).Payload=json.RawMessage(`{"phase":"waiting"}`)
        }
        return err
    }
    return emit("ok")
}

func TestIntrospectionRevokesPendingWork(t *testing.T){
    for _,phase:=range []string{"queued","waiting"}{
        for _,change:=range []string{"poll","app","device","tool","tag"}{
        t.Run(phase+"/"+change,func(t *testing.T){
            var revoked atomic.Bool
            c:=claims{Tools:grantedTools{},Active:true,Iss:"https://issuer.test",Aud:"resource",Sub:"user",Client:"guard",App:"app",Tenant:"t",Grant:"g",TokenType:"DPoP",Scope:"session:create session:read chat:send mcp:discover mcp:invoke",Exp:time.Now().Unix()+300}
            c.Cnf.JKT="device"
            if change=="tag"{c.Tags=serviceTags{"coding","chat"}}
            c.Tools=grantedTools{"guard/guard_usage"}
            c.MCP=map[string][]string{"guard":{"guard_usage"}}
            inspected:=make(chan struct{},1)
            issuer:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
                if revoked.Load(){
                    now:=c
                    switch change{
                    case "tag":now.Tags=serviceTags{"chat"}
                    case "device":now.Cnf.JKT="replacement"
                    case "tool":now.Tools=grantedTools{"guard/guard_status"};now.MCP=map[string][]string{"guard":{"guard_status"}}
                    default:now.Active=false
                    }
                    json.NewEncoder(w).Encode(now)
                    return
                }
                json.NewEncoder(w).Encode(c)
                select{case inspected<-struct{}{}:default:}
            }))
            defer issuer.Close()
            root:=t.TempDir()
            if err:=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
            b:=&revokeBroker{started:make(chan struct{}),release:make(chan struct{})}
            svc,err:=core.OpenTextService("resource",root,b,core.Limits{HTTPSSlotMode:core.SlotMultiplexed,Scheduler:&core.Schedule{MaxPending:2,MaxPendingBytes:4<<20,QueueSeconds:15,SuspendOnToolWait:true}})
            if err!=nil{t.Fatal(err)}
            defer svc.Close()
            v:=&verifier{instance:svc.Instance(),client:*issuer.Client(),endpoint:issuer.URL,
                cfg:Config{Audience:c.Aud,Issuer:c.Iss,Applications:map[string]Application{"guard":{"t","app"}}}}
            if change=="tag"{v.tags=serviceTags{"coding"}}
            ctx,cancel:=context.WithTimeout(context.Background(),9*time.Second);defer cancel()
            a,err:=v.inspect(ctx,"original","chat:send");if err!=nil{t.Fatal(err)}
            <-inspected
            revoke:=func(){revoked.Store(true)}
            if change!="poll"{
                signal:=make(chan func(),1)
                svc.ObserveAuthorization(func(ctx context.Context,notify func()){signal<-notify;<-ctx.Done()})
                notify:=<-signal
                revoke=func(){revoked.Store(true);notify()}
            }
            create:=func()string{
                id,err:=svc.Create(a.sessions);if err!=nil{t.Fatal(err)}
                return id
            }
            wait:=func(ch <-chan struct{}){
                t.Helper()
                select{case <-ch:case <-ctx.Done():t.Fatal("timeout",phase)}
            }
            terminal:=func(id,kind string){
                t.Helper()
                for{
                    changed,stop:=svc.Watch(a.sessions,id)
                    events,err:=svc.Events(a.sessions,id,&core.TextCursor{})
                    if err!=nil{stop();t.Fatal(err)}
                    if len(events)>0&&events[len(events)-1].Kind!="delta"{
                        stop()
                        if events[len(events)-1].Kind!=kind{t.Fatal(events)}
                        return
                    }
                    wait(changed);stop()
                }
            }
            current:=func(ctx context.Context)bool{return v.current(ctx,a)}
            valid:=func(context.Context)bool{return true}
            id:=create()
            if phase=="queued"{
                first:=create()
                if _,err=svc.Submit(a.sessions,first,"one","block",valid);err!=nil{t.Fatal(err)}
                wait(b.started)
                if _,err=svc.Submit(a.sessions,id,"two","queued",current);err!=nil{t.Fatal(err)}
                wait(inspected)
                start:=time.Now()
                revoke()
                terminal(id,"error")
                if change!="poll"&&time.Since(start)>=1500*time.Millisecond{t.Fatal("missed invalidation")}
                close(b.release)
                terminal(first,"done")
            }else{
                tools:=&core.ToolBinding{ID:randomID(),Tools:[]adapter.HostTool{{Server:"guard",Name:"guard_usage",Scope:"mcp:invoke",Schema:json.RawMessage(`{"type":"object"}`)}}}
                mid,err:=svc.SubmitShared(a.sessions,id,"one",[]attachment.Part{{Type:"text",Text:"tool"}},current,a.tools(),tools)
                if err!=nil{t.Fatal(err)}
                var call string
                for call==""{
                    changed,stop:=svc.Watch(a.sessions,id)
                    call=svc.PendingTool(a.sessions,a.tools(),id,mid,tools.ID)
                    if call==""{wait(changed)}
                    stop()
                }
                claim,err:=svc.ToolAction(a.sessions,a.tools(),id,mid,tools.ID,call,"claim","",nil);if err!=nil{t.Fatal(err)}
                start:=time.Now()
                revoke()
                terminal(id,"error")
                if change!="poll"&&time.Since(start)>=1500*time.Millisecond{t.Fatal("missed invalidation")}
                if _,err=svc.ToolAction(a.sessions,a.tools(),id,mid,tools.ID,call,"result",claim.(core.ToolClaim).Ticket,&core.ToolReply{Text:"late"});err==nil{t.Fatal("late reply accepted")}
            }
            if b.calls.Load()!=1{t.Fatal("revoked work executed",b.calls.Load())}
            next:=create()
            if _,err=svc.Submit(a.sessions,next,"next","fresh",valid);err!=nil{t.Fatal(err)}
            terminal(next,"done")
        })
        }
    }
}
