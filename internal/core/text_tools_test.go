package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "context"
    "encoding/json"
    "os"
    "testing"
    "time"
)

func TestSharedToolBinding(t *testing.T){
    root:=t.TempDir()
    if err:=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
    broker:=hostBroker{}
    g,err:=OpenTextService("resource",root,broker,Limits{});if err!=nil{t.Fatal(err)}
    defer g.Close()
    sub:=identity.ConsumerSubject("issuer","tenant","app","owner","resource","session:create session:read chat:send mcp:discover mcp:invoke workspace:read",time.Now().Add(time.Hour))
    anon:=true
    m:=session.Bind(sub.WithClaimProof("client","key",&anon,time.Now().Unix()),identity.Consumer,"resource")
    access:=ToolAccess{Client:"client",Thumb:"thumb",Grant:"grant",Scopes:[]string{"workspace:read"}}
    tool:=adapter.HostTool{Name:"workspace_read",Server:"builtin",Scope:"workspace:read",Schema:json.RawMessage(`{"type":"object"}`)}
    binding,_:=session.NewMessageID()
    b:=ToolBinding{ID:binding,Tools:[]adapter.HostTool{tool}}
    if !access.valid(&b){t.Fatal("valid read denied")}
    tool.Name="workspace_delete"
    if access.allows(tool){t.Fatal("forged scope")}
    h:=&hostChannel{access:access,binding:b,current:func(context.Context)bool{return true},stopped:make(chan struct{})}
    defer h.close()
    g.channels=map[string]*hostChannel{textDigest(m.Owner(),"sid","mid"):h}
    ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second)
    defer cancel()
    done:=make(chan error,1)
    go func(){_,e:=h.Call(ctx,"workspace_read",json.RawMessage(`{"path":"example"}`));done<-e}()
    id:=""
    for id==""&&ctx.Err()==nil{id=g.PendingTool(m,access,"sid","mid",binding);time.Sleep(time.Millisecond)}
    if id==""{t.Fatal("no pending call")}
    wrong:=access;wrong.Thumb="other"
    if g.PendingTool(m,wrong,"sid","mid",binding)!=""||g.PendingTool(m,access,"sid","other",binding)!=""{t.Fatal("wrong binding")}
    action:=func(kind,ticket string,reply *ToolReply)(any,error){return g.ToolAction(m,access,"sid","mid",binding,id,kind,ticket,reply)}
    first,e:=action("claim","",nil);if e!=nil{t.Fatal(e)}
    second,e:=action("claim","",nil);if e!=nil||first.(ToolClaim).Ticket!=second.(ToolClaim).Ticket{t.Fatal("claim changed")}
    if _,e=action("result","wrong",&ToolReply{});e==nil{t.Fatal("wrong ticket")}
    ticket:=first.(ToolClaim).Ticket
    if _,e=action("result",ticket,&ToolReply{});e!=nil{t.Fatal(e)}
    if e=<-done;e!=nil{t.Fatal(e)}
    if _,e=action("result",ticket,&ToolReply{});e==nil{t.Fatal("duplicate reply")}
}

type hostBroker struct{sessionBroker}
func(hostBroker)Binding()(string,string,string){return "codex-main","1440ccba-26d1-4be1-891f-ef9849f54519","codex"}
