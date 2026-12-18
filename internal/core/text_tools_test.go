package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "context"
    "encoding/json"
    "errors"
    "os"
    "strings"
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
    access:=ToolAccess{Client:"client",Thumb:"thumb",Grant:"grant",Granted:[]string{"builtin/workspace_read"},Scopes:[]string{"mcp:discover","mcp:invoke","workspace:read"}}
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
    previous:=id
    go func(){_,e:=h.Call(ctx,"workspace_read",json.RawMessage(`{"path":"another"}`));done<-e}()
    id=""
    for id==""&&ctx.Err()==nil{id=g.PendingTool(m,access,"sid","mid",binding);time.Sleep(time.Millisecond)}
    if id==""||id==previous{t.Fatal("missing distinct second call")}
    raw,e:=action("claim","",nil);if e!=nil{t.Fatal(e)}
    claim:=raw.(ToolClaim)
    deadline,_:=ctx.Deadline()
    if claim.Ticket==ticket||claim.Expires>deadline.Unix(){t.Fatal("wrong ticket or deadline")}
    if _,e=action("result",ticket,&ToolReply{});e==nil{t.Fatal("ticket crossed calls")}
    if _,e=action("result",claim.Ticket,&ToolReply{Text:"denied",Error:true});e!=nil{t.Fatal(e)}
    if e=<-done;!errors.Is(e,errHostTool){t.Fatal("tool error became successful output",e)}
}

func TestBuiltinUIBinding(t *testing.T){
    root:=t.TempDir()
    if err:=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
    g,err:=OpenTextService("resource",root,hostBroker{},Limits{});if err!=nil{t.Fatal(err)}
    defer g.Close()
    for _,tt:=range []struct{name,scope string}{
        {"app_inspect","app:inspect"},{"app_wait","app:inspect"},
        {"app_execute","app:execute"},{"app_snapshot","app:snapshot"},
    }{
        t.Run(tt.name,func(t *testing.T){
            sub:=identity.ConsumerSubject("issuer","tenant","app","owner","resource","session:read chat:send mcp:discover mcp:invoke "+tt.scope,time.Now().Add(time.Hour))
            m:=session.Bind(sub,identity.Consumer,"resource")
            a:=ToolAccess{Client:"client",Thumb:"device",Grant:"grant",Granted:[]string{"builtin/"+tt.name},Scopes:[]string{"mcp:discover","mcp:invoke",tt.scope}}
            tool:=adapter.HostTool{Server:"builtin",Name:tt.name,Scope:tt.scope,Schema:json.RawMessage(`{"type":"object"}`)}
            id,_:=session.NewMessageID()
            b:=ToolBinding{ID:id,Tools:[]adapter.HostTool{tool}}
            if !a.valid(&b){t.Fatal("UI binding requires unrelated access")}
            reduced:=a
            reduced.Scopes=[]string{"workspace:read","workspace:write","workspace:delete","shell:run"}
            for _,scope:=range []string{"app:inspect","app:execute","app:snapshot"}{
                if scope!=tt.scope{reduced.Scopes=append(reduced.Scopes,scope)}
            }
            if reduced.valid(&b){t.Fatal("other scopes enabled UI tool")}
            forged:=tool
            forged.Server,forged.Scope="guard","mcp:invoke"
            reduced.Allowed=map[string][]string{"guard":{tt.name},"Builtin":{"guard_usage"}}
            if reduced.allows(forged){t.Fatal("extension impersonated UI tool")}
            forged.Name,forged.Server="guard_usage","Builtin"
            if reduced.allows(forged){t.Fatal("extension impersonated built-in server")}
            forged=tool
            forged.Scope="workspace:read"
            if reduced.allows(forged){t.Fatal("scope substitution")}
            h:=&hostChannel{access:a,binding:b,current:func(context.Context)bool{return true},stopped:make(chan struct{})}
            defer h.close()
            g.channels=map[string]*hostChannel{textDigest(m.Owner(),"sid","mid"):h}
            ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second)
            defer cancel()
            const args=`{"target":"dynamic-host-id"}`
            done:=make(chan error,1)
            go func(){_,e:=h.Call(ctx,tt.name,json.RawMessage(args));done<-e}()
            pending:=func(access ToolAccess)string{return g.PendingTool(m,access,"sid","mid",id)}
            call:=""
            for call==""&&ctx.Err()==nil{call=pending(a);time.Sleep(time.Millisecond)}
            if call==""||pending(reduced)!=""{t.Fatal("incorrect pending event authorization")}
            action:=func(access ToolAccess,kind,ticket string,result *ToolReply)(any,error){
                return g.ToolAction(m,access,"sid","mid",id,call,kind,ticket,result)
            }
            if _,e:=action(reduced,"claim","",nil);e==nil{t.Fatal("claim without scope")}
            sibling:=a
            sibling.Granted=[]string{"builtin/app_wait"}
            if tt.name=="app_inspect"{
                if !sibling.ValidGrant(){t.Fatal("invalid sibling fixture")}
                if pending(sibling)!=""{t.Fatal("sibling shared pending event")}
                if _,e:=action(sibling,"claim","",nil);e==nil{t.Fatal("claim with sibling grant")}
            }
            raw,e:=action(a,"claim","",nil);if e!=nil{t.Fatal(e)}
            claim:=raw.(ToolClaim)
            if claim.Name!=tt.name||string(claim.Args)!=args{t.Fatal("host routing changed")}
            reply:=&ToolReply{Text:"fixture"}
            if _,e=action(reduced,"result",claim.Ticket,reply);e==nil{t.Fatal("result without scope")}
            if tt.name=="app_inspect"{
                if _,e=action(sibling,"result",claim.Ticket,reply);e==nil{t.Fatal("result with sibling grant")}
            }
            oversized:=&ToolReply{Text:strings.Repeat("x",(32<<10)+1)}
            if _,e=action(a,"result",claim.Ticket,oversized);e!=ErrTextInput{t.Fatal("oversized text accepted")}
            large:=&ToolReply{Text:`{"summary":"ok","imageJPEG":"`+strings.Repeat("A",1092267)+`="}`}
            if tt.name=="app_snapshot"{
                large.Error=true
                if _,e=action(a,"result",claim.Ticket,large);e!=ErrTextInput{t.Fatal("oversized failure accepted")}
                large.Error=false
                reply=large
            }else if _,e=action(a,"result",claim.Ticket,large);e!=ErrTextInput{t.Fatal("size exception for unrelated tool")}
            if _,e=action(a,"result",claim.Ticket,reply);e!=nil{t.Fatal(e)}
            if e=<-done;e!=nil{t.Fatal(e)}
        })
    }
}

func TestWorkspaceSearchReplies(t *testing.T){
    root:=t.TempDir()
    if err:=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
    g,err:=OpenTextService("resource",root,hostBroker{},Limits{});if err!=nil{t.Fatal(err)}
    defer g.Close()
    sub:=identity.ConsumerSubject("issuer","tenant","app","owner","resource","session:read chat:send mcp:discover mcp:invoke workspace:read",time.Now().Add(time.Hour))
    m:=session.Bind(sub,identity.Consumer,"resource")
    a:=ToolAccess{Client:"client",Thumb:"device",Grant:"grant",Scopes:[]string{"mcp:discover","mcp:invoke","workspace:read"},Granted:[]string{"builtin/workspace_search","builtin/workspace_read","ext/search"},Allowed:map[string][]string{"ext":{"search"}}}
    const page=`{"files":[],"truncated":true,"reason":"entry_limit","nextCursor":"opaque"}`
    for _,tt:=range []struct{name,tool,text,code,hint string}{
        {"arguments","workspace_search","search_invalid_arguments","search_invalid_arguments","参数无效"},
        {"cursor","workspace_search","search_invalid_cursor","search_invalid_cursor","续页"},
        {"timeout","workspace_search","search_timeout","search_timeout","超时"},
        {"cancel","workspace_search","search_cancelled","search_cancelled","取消"},
        {"access","workspace_search","search_access_denied","search_access_denied","无权访问"},
        {"approval","workspace_search","search_approval_denied","search_approval_denied","宿主未批准"},
        {"user","workspace_search","search_user_denied","search_user_denied","用户已拒绝"},
        {"failed","workspace_search","search_failed","search_failed","搜索失败"},
        {"detail","workspace_search","search_timeout\nprivate","tool_failed",""},
        {"space","workspace_search","search_user_denied ","tool_failed",""},
        {"case","workspace_search","SEARCH_FAILED","tool_failed",""},
        {"unknown","workspace_search","search_private","tool_failed",""},
        {"other builtin","workspace_read","search_user_denied","tool_failed",""},
        {"extension","search","search_timeout","tool_failed",""},
        {"success","workspace_search","search_timeout","",""},
        {"truncated","workspace_search",page,"",""},
    }{
        t.Run(tt.name,func(t *testing.T){
            tool:=adapter.HostTool{Server:"builtin",Name:tt.tool,Scope:"workspace:read",Schema:json.RawMessage(`{"type":"object"}`)}
            if tt.tool=="search"{tool.Server="ext";tool.Scope="mcp:invoke"}
            id,_:=session.NewMessageID()
            b:=ToolBinding{ID:id,Tools:[]adapter.HostTool{tool}}
            if !a.valid(&b){t.Fatal("invalid binding")}
            h:=&hostChannel{access:a,binding:b,current:func(context.Context)bool{return true},stopped:make(chan struct{})}
            defer h.close()
            g.channels=map[string]*hostChannel{textDigest(m.Owner(),"sid","mid"):h}
            ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second)
            defer cancel()
            done:=make(chan error,1)
            var output string
            go func(){
                var e error
                output,e=h.Call(ctx,tt.tool,json.RawMessage(`{"query":"needle"}`))
                if e!=nil{h.HostFailure(e)}
                done<-e
            }()
            cid:=""
            for cid==""&&ctx.Err()==nil{cid=g.PendingTool(m,a,"sid","mid",id);time.Sleep(time.Millisecond)}
            raw,e:=g.ToolAction(m,a,"sid","mid",id,cid,"claim","",nil);if e!=nil{t.Fatal(e)}
            reply:=&ToolReply{Text:tt.text,Error:tt.code!=""}
            if _,e=g.ToolAction(m,a,"sid","mid",id,cid,"result","wrong",reply);e==nil||h.failureCode()!=""{t.Fatal("invalid ticket changed turn")}
            if _,e=g.ToolAction(m,a,"sid","mid",id,cid,"result",raw.(ToolClaim).Ticket,reply);e!=nil{t.Fatal(e)}
            e=<-done
            if h.failureCode()!=tt.code{t.Fatal("unexpected classification",h.failureCode())}
            if tt.code==""{
                var got ToolReply
                if e!=nil||json.Unmarshal([]byte(output),&got)!=nil||got!=*reply{t.Fatal("successful result changed")}
                return
            }
            if !errors.Is(e,errHostTool)||output!=""{t.Fatal("host error reached model")}
            row:=session.TextSession{Turns:[]session.TextTurn{{ID:"mid",Status:"error",Failure:h.failureCode()}}}
            events:=textEvents(row)
            if len(events)!=1||events[0].Kind!="error"{t.Fatal("missing error event")}
            msg:=events[0].Text
            if !strings.HasPrefix(msg,"["+tt.code+"]")||!strings.Contains(msg,tt.hint)||strings.Contains(msg,"private")||
                strings.Contains(msg,"用户已拒绝")!=(tt.code=="search_user_denied"){t.Fatal("unsafe search error",msg)}
        })
    }
}

func TestHostFailureEvents(t *testing.T){
    for _,tt:=range []struct{err error;prefix string}{
        {adapter.ErrHostBudget,"[tool_limit]"},
        {context.DeadlineExceeded,"[timeout]"},
        {context.Canceled,"[interrupted]"},
        {identity.ErrRevoked,"[interrupted]"},
        {errHostTool,"[tool_failed]"},
        {errors.New("private exception"),"[model_failed]"},
        {nil,"[turn_failed]"},
    }{
        h:=&hostChannel{}
        if tt.err!=nil{h.HostFailure(tt.err);h.HostFailure(context.Canceled)}
        code:=h.failureCode()
        if tt.err==nil{code="private persisted data"}
        row:=session.TextSession{ID:"sid",Turns:[]session.TextTurn{{ID:"mid",Status:"error",Failure:code}}}
        events:=textEvents(row)
        if len(events)!=1||events[0].Kind!="error"||!strings.HasPrefix(events[0].Text,tt.prefix)||strings.Contains(events[0].Text,"private"){t.Fatal("unsafe failure event",tt.prefix)}
    }
}

type hostBroker struct{sessionBroker}
func(hostBroker)Binding()(string,string,string){return "codex-main","1440ccba-26d1-4be1-891f-ef9849f54519","codex"}
