package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net/http"
    "net/http/httptest"
    "os"
    "strings"
    "testing"
    "time"
)

// A scripted Responses peer exercises the real per-turn gate and ticket
// exchange. No Guard process, model credential or network service is used.
const guardPrompt="打开安全模式 然后启动服务"

type guardStep struct{name,args,result string}
var guardSteps=[]guardStep{
    {"guard_status",`{}`,`{"ok":true,"binding":"before"}`},
    {"guard_enable_protection",`{"binding":"before","requestId":"f0cbbef0-2202-4ec3-965a-f64cc31a0864"}`,`{"ok":true,"state":"accepted"}`},
    {"guard_operation_status",`{"requestId":"f0cbbef0-2202-4ec3-965a-f64cc31a0864"}`,`{"ok":true,"state":"protection_selected","protected":true}`},
    {"guard_services",`{}`,`{"ok":true,"binding":"after","selected":["demo"],"protected":true}`},
    {"guard_start",`{"binding":"after","services":["demo"],"requestId":"bf6e0f3c-e931-4f48-a423-42b7439ae04a"}`,`{"ok":true,"state":"accepted"}`},
    {"guard_operation_status",`{"requestId":"bf6e0f3c-e931-4f48-a423-42b7439ae04a"}`,`{"ok":true,"state":"completed"}`},
}

type guardBroker struct{hostBroker}
func(guardBroker)BeginInput(_ session.TextHandle,_ string,files []attachment.File)(execution.TextInvocation,error){
    return &guardInvocation{files:files},nil
}

type guardInvocation struct{
    tools adapter.HostTools
    files []attachment.File
    round int
    reviews int
}
func(v *guardInvocation)BindHostTools(tools adapter.HostTools)error{v.tools=tools;return nil}
func(v *guardInvocation)Close(){}
func(v *guardInvocation)Complete(ctx context.Context,row *session.TextSession,bind func(string,string)error,emit func(string)error)error{
    if v.tools==nil{return errors.New("missing binding")}
    if err:=bind("codex",adapter.AstraBaseline);err!=nil{return err}
    data,err:=adapter.Lookup("codex").PrepareInput(execution.ModelTurns(ctx,row.Turns),v.files)
    if err!=nil{return err}
    req:=httptest.NewRequest("POST","/v1/responses",strings.NewReader(`{"model":"`+adapter.AstraBaseline+`","stream":true,"input":"placeholder","tools":[{"name":"untrusted"}]}`))
    req.Header.Set("Authorization","Bearer fixture")
    w:=httptest.NewRecorder()
    adapter.CodexHostGate(ctx,adapter.AstraBaseline,data.History,v,v.tools).ServeHTTP(w,req)
    if w.Code!=200||v.round!=len(guardSteps)+1||v.reviews!=2||!strings.Contains(w.Body.String(),"verified")||strings.Contains(w.Body.String(),"function_call"){return adapter.ErrCodexText}
    return emit("verified")
}
func(v *guardInvocation)RoundTrip(r *http.Request)(*http.Response,error){
    if r.Header.Get("Accept")=="application/json"{
        var review struct{Input string;Tools []any;Choice string `json:"tool_choice"`;Store,Stream bool}
        var input struct{Current,Operation string;Prior []string}
        if json.NewDecoder(r.Body).Decode(&review)!=nil||json.Unmarshal([]byte(review.Input),&input)!=nil||
            review.Choice!="none"||review.Tools==nil||len(review.Tools)!=0||review.Store||review.Stream||
            input.Current!=guardPrompt||len(input.Prior)!=0||strings.Contains(review.Input,"fixture")||
            strings.Contains(review.Input,"binding")||strings.Contains(review.Input,"accepted"){return nil,adapter.ErrCodexText}
        var target string
        switch input.Operation{
        case "guard_enable_protection":target="protection"
        case "guard_start":target="selected"
        default:return nil,adapter.ErrCodexText
        }
        v.reviews++
        body:=`{"status":"completed","output":[{"type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"{\"kind\":\"direct\",\"targets\":[\"`+target+`\"]}"}]}]}`
        return &http.Response{StatusCode:200,Header:http.Header{"Content-Type":{"application/json"}},Body:io.NopCloser(strings.NewReader(body))},nil
    }
    var p struct{
        Input []struct{Role,Type,Output string;Content json.RawMessage;ID string `json:"call_id"`}
        Tools []struct{Type,Name,Description string;Parameters json.RawMessage}
    }
    if json.NewDecoder(r.Body).Decode(&p)!=nil||len(p.Input)!=1+2*v.round||p.Input[0].Role!="user"{return nil,adapter.ErrCodexText}
    if len(v.files)==0{
        if string(p.Input[0].Content)!=`"`+guardPrompt+`"`{return nil,adapter.ErrCodexText}
    }else{
        var parts []struct{Type,Text string}
        if json.Unmarshal(p.Input[0].Content,&parts)!=nil||len(parts)!=2||!strings.HasSuffix(parts[0].Text,guardPrompt)||!strings.Contains(parts[0].Text,`"pane":"fixture"`)||
            parts[1].Type!="input_text"||parts[1].Text!="Attached text/plain data:\nfixture"{return nil,adapter.ErrCodexText}
    }
    catalog:=v.tools.Catalog()
    if len(p.Tools)!=len(catalog){return nil,adapter.ErrCodexText}
    for n,tool:=range p.Tools{
        if tool.Type!="function"||tool.Name!=catalog[n].Name||tool.Description!=catalog[n].Description||string(tool.Parameters)!=string(catalog[n].Schema){return nil,adapter.ErrCodexText}
    }
    for n:=0;n<v.round;n++{
        call,reply:=p.Input[1+2*n],p.Input[2+2*n]
        var result ToolReply
        if call.ID!=fmt.Sprint(n)||reply.ID!=call.ID||reply.Type!="function_call_output"||json.Unmarshal([]byte(reply.Output),&result)!=nil||result.Error||result.Text!=guardSteps[n].result{return nil,adapter.ErrCodexText}
    }
    stream:=""
    item:=map[string]any{"type":"message","content":[]any{map[string]string{"type":"output_text","text":"verified"}}}
    if v.round<len(guardSteps){
        step:=guardSteps[v.round]
        item=map[string]any{"type":"function_call","status":"completed","name":step.name,"arguments":step.args,"call_id":fmt.Sprint(v.round)}
        stream="event: response.output_item.added\ndata: {\"type\":\"response.output_item.added\",\"item\":{\"type\":\"function_call\"}}\n\n"+
            "data: {\"type\":\"response.function_call_arguments.delta\",\"delta\":\"{\"}\n\n"
        raw,_:=json.Marshal(item)
        stream+=`data: {"type":"response.output_item.done","item":`+string(raw)+"}\n\n"
    }
    raw,_:=json.Marshal(item)
    stream+=`data: {"type":"response.completed","response":{"status":"completed","output":[`+string(raw)+`]}}`+"\n\n"
    v.round++
    return &http.Response{StatusCode:200,Header:http.Header{"Content-Type":{"text/event-stream"}},Body:io.NopCloser(strings.NewReader(stream))},nil
}

func TestGuardSharedTurn(t *testing.T){
    for _,mode:=range []string{"success","denied","attachment"}{
        t.Run(mode,func(t *testing.T){
            failure:=mode=="denied"
            root:=t.TempDir()
            if err:=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
            g,err:=OpenTextService("resource",root,guardBroker{},Limits{});if err!=nil{t.Fatal(err)}
            defer g.Close()
            sub:=identity.ConsumerSubject("issuer","tenant","guard","user","resource","session:create session:read chat:send mcp:discover mcp:invoke attachment:read attachment:upload",time.Now().Add(time.Hour))
            anon:=true
            m:=session.Bind(sub.WithClaimProof("client","key",&anon,time.Now().Unix()),identity.Consumer,"resource")
            sid,err:=g.Create(m);if err!=nil{t.Fatal(err)}
            names:=[]string{"guard_usage","guard_status","guard_services","guard_enable_protection","guard_start","guard_operation_status","guard_diagnostics"}
            access:=ToolAccess{Client:"client",Thumb:"key",Grant:"grant",Allowed:map[string][]string{"guard":names}}
            for _,name:=range names{access.Granted=append(access.Granted,"guard/"+name)}
            id,_:=session.NewMessageID()
            binding:=&ToolBinding{ID:id}
            for _,name:=range names{
                binding.Tools=append(binding.Tools,adapter.HostTool{Name:name,Server:"guard",Scope:"mcp:invoke",Description:"fixture "+name,Schema:json.RawMessage(`{"type":"object"}`)})
            }
            parts:=[]attachment.Part{{Type:"text",Text:guardPrompt}}
            var page json.RawMessage
            if mode=="attachment"{
                page=json.RawMessage(`{"pane":"fixture","selectedServices":["other"]}`)
                file,e:=g.Upload(context.Background(),m,sid,"upload","text/plain",attachment.Digest([]byte("fixture")),strings.NewReader("fixture"),func(context.Context)bool{return true})
                if e!=nil{t.Fatal(e)}
                parts=append(parts,attachment.Part{Type:"attachment",ID:file.ID})
            }
            mid,err:=g.SubmitWithContext(m,sid,"turn",parts,func(context.Context)bool{return true},access,binding,page)
            if err!=nil{t.Fatal(err)}
            expected:=len(guardSteps)
            if failure{expected=2}
            deadline:=time.Now().Add(5*time.Second)
            seen:=map[string]bool{}
            for i:=0;time.Now().Before(deadline);{
                call:=g.PendingTool(m,access,sid,mid,id)
                if call!=""{
                    if i>=expected||seen[call]{t.Fatal("unexpected extra tool request",i)}
                    raw,e:=g.ToolAction(m,access,sid,mid,id,call,"claim","",nil);if e!=nil{t.Fatal(e)}
                    claim:=raw.(ToolClaim)
                    step:=guardSteps[i]
                    if i==1||i==4{
                        want:=ToolIntent{1,"allow",mid,call}
                        if claim.Intent==nil||*claim.Intent!=want{t.Fatal("incorrect decision",i,claim.Intent)}
                        claim.Intent.Decision="deny"
                        again,e:=g.ToolAction(m,access,sid,mid,id,call,"claim","",nil)
                        if e!=nil||again.(ToolClaim).Ticket!=claim.Ticket||*again.(ToolClaim).Intent!=want{t.Fatal("unstable claim")}
                    }else if claim.Intent!=nil{t.Fatal("unrelated tool reviewed")}
                    if claim.Name!=step.name||string(claim.Args)!=step.args||seen[claim.Ticket]||claim.Expires<=time.Now().Unix(){t.Fatal("wrong tool claim",i)}
                    seen[claim.Ticket]=true
                    seen[call]=true
                    result:=&ToolReply{Text:step.result}
                    if failure&&i==1{result=&ToolReply{Error:true,Text:"denied"}}
                    if _,e=g.ToolAction(m,access,sid,mid,id,call,"result",claim.Ticket,result);e!=nil{t.Fatal(e)}
                    i++
                }
                events,e:=g.Events(m,sid,&TextCursor{});if e!=nil{t.Fatal(e)}
                if len(events)>0{
                    last:=events[len(events)-1]
                    if last.Kind=="done"||last.Kind=="error"{
                        if i!=expected||last.Message!=mid{t.Fatal("incomplete workflow",i,last.Kind)}
                        if failure{
                            if last.Kind!="error"||len(events)!=1||!strings.HasPrefix(last.Text,"[tool_failed]")||strings.Contains(last.Text,"denied"){t.Fatal("denied action not reported safely")}
                            replay,e:=g.Events(m,sid,&TextCursor{})
                            if e!=nil||len(replay)!=1||replay[0]!=last{t.Fatal("failure changed on reconnect")}
                        }else if last.Kind!="done"||events[0].Text!="verified"{t.Fatal("missing final answer")}
                        return
                    }
                }
                time.Sleep(time.Millisecond)
            }
            t.Fatal("turn timed out")
        })
    }
}
