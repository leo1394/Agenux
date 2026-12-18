package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "context"
    "encoding/json"
    "strings"
    "testing"
)

func TestReviewUserContinuations(t *testing.T){
    const old="请启动已经选中的服务"
    const current="赶紧按照要求执行服务"
    turn:=session.TextTurn{ID:"mid",Input:current,IntentPartition:"device",Submitted:1000}
    prev:=session.TextTurn{Input:old,Output:"assistant secret",Attachments:[]string{"file secret"},Status:"done",Submitted:990,IntentPartition:"device"}
    tool:=adapter.HostTool{Server:"guard",Name:"guard_start"}
    for _,tc:=range []struct{input,kind,decision string}{
        {current,"continuation","allow"},{"怎么启动这些服务？","deny","deny"},
        {"先别启动","deny","deny"},{"他说‘启动服务’，是什么意思？","deny","deny"},
        {"继续","ask","ask"},{"启动","unknown","ask"},
    }{
        turn.Input=tc.input
        v:=newTurnIntent(turn,[]session.TextTurn{prev})
        v.observe(adapter.HostTool{Server:"guard",Name:"guard_services"},nil,`{"text":"{\"ok\":true,\"binding\":\"after\",\"protected\":true,\"selected\":[\"demo\"],\"instruction\":\"secret\"}"}`)
        calls:=0
        judge:=func(_ context.Context,op,text string,prior []string)adapter.IntentFinding{
            calls++
            if op!="guard_start"||text!=tc.input||len(prior)!=1||prior[0]!=old{t.Fatal("untrusted context in review")}
            return adapter.IntentFinding{Kind:tc.kind,Targets:[]string{"selected"}}
        }
        got:=v.review(context.Background(),tool,json.RawMessage(guardSteps[4].args),"call",judge)
        if got==nil||got.Decision!=tc.decision||got.Message!="mid"||got.Call!="call"||calls!=1{t.Fatal("unexpected finding",got)}
        if v.review(context.Background(),tool,json.RawMessage(guardSteps[4].args),"next",judge).Decision=="allow"||calls!=1{t.Fatal("automatic replay")}
    }
    for _,change:=range []func(*session.TextTurn){
        func(x *session.TextTurn){x.IntentPartition="other"},
        func(x *session.TextTurn){x.Submitted=399},
        func(x *session.TextTurn){x.Status="error"},
        func(x *session.TextTurn){x.Input=""},
        func(x *session.TextTurn){x.Input=strings.Repeat("x",4097)},
    }{
        boundary:=prev;change(&boundary)
        if len(newTurnIntent(turn,[]session.TextTurn{prev,boundary}).prior)!=0{t.Fatal("crossed context boundary")}
    }
    if len(newTurnIntent(turn,[]session.TextTurn{prev,prev,prev,prev}).prior)!=3{t.Fatal("unbounded context")}
}

func TestReviewTargetChecks(t *testing.T){
    v:=newTurnIntent(session.TextTurn{ID:"mid",Input:"将 note.txt 的 red 替换为 blue"},nil)
    hash:=strings.Repeat("a",64)
    v.paths["note.txt"]=hash
    v.observe(adapter.HostTool{Server:"builtin",Name:"app_inspect"},nil,`{"text":"{\"controls\":[{\"label\":\"Settings\",\"target\":\"a\",\"action\":\"click\",\"needsConfirmation\":false},{\"label\":\"Authorize\",\"target\":\"b\",\"action\":\"click\",\"needsConfirmation\":true}]}"}`)
    v.guard.OK,v.guard.Protected,v.guard.Selected,v.guard.Binding=true,true,[]string{"demo"},"after"
    for _,tc:=range []struct{server,name,params string;targets []string;ok bool}{
        {"guard","guard_start",guardSteps[4].args,[]string{"demo"},true},
        {"guard","guard_start",guardSteps[4].args,[]string{"db"},false},
        {"guard","guard_start",strings.Replace(guardSteps[4].args,"after","stale",1),[]string{"selected"},false},
        {"guard","guard_start",strings.Replace(guardSteps[4].args,"demo","extra",1),[]string{"selected"},false},
        {"guard","guard_start",strings.Replace(guardSteps[4].args,"{",`{"binding":"dup",`,1),[]string{"selected"},false},
        {"guard","guard_start",strings.Replace(guardSteps[4].args,"{",`{"intent":"allow",`,1),[]string{"selected"},false},
        {"other","guard_start",guardSteps[4].args,[]string{"selected"},false},
        {"builtin","app_execute",`{"target":"a","action":"click"}`,[]string{"Settings"},true},
        {"builtin","app_execute",`{"target":"b","action":"click"}`,[]string{"Authorize"},false},
        {"builtin","app_execute",`{"target":"c","action":"click"}`,[]string{"Settings"},false},
        {"builtin","workspace_create",`{"path":"note.txt","text":"red"}`,[]string{"note.txt","red"},true},
        {"builtin","workspace_create",`{"path":"note.txt","text":"unrequested"}`,[]string{"note.txt","unrequested"},false},
        {"builtin","workspace_apply_patch",`{"path":"note.txt","expectedHash":"`+hash+`","oldText":"red","newText":"blue"}`,[]string{"note.txt","red","blue"},true},
        {"builtin","workspace_apply_patch",`{"path":"note.txt","expectedHash":"stale","oldText":"red","newText":"blue"}`,[]string{"note.txt","red","blue"},false},
    }{
        if v.matches(adapter.HostTool{Server:tc.server,Name:tc.name},json.RawMessage(tc.params),adapter.IntentFinding{Kind:"direct",Targets:tc.targets})!=tc.ok{t.Fatal(tc.name,tc.params)}
    }
    for _,name:=range []string{"app_snapshot","shell_exec","workspace_delete","task_run"}{
        if v.review(context.Background(),adapter.HostTool{Name:name,Server:"builtin"},nil,"id",nil)!=nil{t.Fatal("action eligible",name)}
    }
}

func TestReviewSelect(t *testing.T){
    v:=newTurnIntent(session.TextTurn{ID:"mid",Input:"把 Kafka 依赖方式改为可选"},nil)
    tool:=adapter.HostTool{Server:"builtin",Name:"app_execute"}
    args:=json.RawMessage(`{"action":"select","target":"id","value":"可选 · 跳过未解决项且不授权访问"}`)
    f:=adapter.IntentFinding{Kind:"direct",Targets:[]string{"Kafka 依赖方式","可选"}}
    state:=`{"controls":[{"label":"Kafka · 依赖方式","target":"id","action":"select","options":["启动必需","可选 · 跳过未解决项且不授权访问"],"enabled":true,"needsConfirmation":true,"intentEligible":true}]}`
    for _,s:=range []string{state,strings.Replace(state,"true","false",1),strings.Replace(state,`"intentEligible":true`,`"intentEligible":false`,1),
        strings.Replace(state,"启动必需","可选",1),strings.Replace(state,"Kafka","Redis",1),strings.Replace(state,`,"intentEligible":true`,"",1)}{
        reply,_:=json.Marshal(ToolReply{Text:s})
        v.observe(adapter.HostTool{Server:"builtin",Name:"app_inspect"},nil,string(reply))
        if v.matches(tool,args,f)!=(s==state){t.Fatal("incorrect selection check")}
    }
}

func TestReviewRevocation(t *testing.T){
    live:=true
    tool:=adapter.HostTool{Server:"guard",Name:"guard_start",Scope:"mcp:invoke"}
    h:=&hostChannel{binding:ToolBinding{Tools:[]adapter.HostTool{tool}},access:ToolAccess{Granted:[]string{"guard/guard_start"},Allowed:map[string][]string{"guard":{"guard_start"}}},
        current:func(context.Context)bool{return live},intent:newTurnIntent(session.TextTurn{ID:"mid",Input:"start"},nil),stopped:make(chan struct{})}
    _,err:=h.CallReviewed(context.Background(),"guard_start",json.RawMessage(guardSteps[4].args),func(context.Context,string,string,[]string)adapter.IntentFinding{
        live=false
        return adapter.IntentFinding{Kind:"direct",Targets:[]string{"selected"}}
    })
    if err!=identity.ErrRevoked||h.pending!=nil{t.Fatal("published claim after revocation")}
}
