package consumerhttp

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/core"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/session"
    "bytes"
    "context"
    "encoding/json"
    "net/http"
    "net/http/httptest"
    "os"
    "testing"
    "time"
)

type grantBroker struct{
    testCLIBroker
    tools adapter.HostTools
}
func(b *grantBroker)Binding()(string,string,string){return "codex-main","1440ccba-26d1-4be1-891f-ef9849f54519","codex"}
func(b *grantBroker)BeginInput(session.TextHandle,string,[]attachment.File)(execution.TextInvocation,error){
    b.calls.Add(1)
    return b,nil
}
func(b *grantBroker)BindHostTools(tools adapter.HostTools)error{b.tools=tools;return nil}
func(b *grantBroker)Complete(_ context.Context,_ *session.TextSession,bind func(string,string)error,emit func(string)error)error{
    if err:=bind("codex",adapter.AstraBaseline);err!=nil{return err}
    return emit("fixture")
}

func TestPartialGrantMessageAdmission(t *testing.T){
    for _,mode:=range []string{"partial","denied","missing"}{
        t.Run(mode,func(t *testing.T){
            root:=t.TempDir()
            if err:=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
            b:=&grantBroker{}
            svc,err:=core.OpenTextService("resource",root,b,core.Limits{});if err!=nil{t.Fatal(err)}
            c:=claims{Active:true,Iss:"https://issuer.test",Aud:"resource",Sub:"user",Client:"guard",App:"app",Tenant:"t",Grant:"g",TokenType:"DPoP",Scope:"session:create session:read chat:send",Exp:time.Now().Unix()+300}
            c.Cnf.JKT="device"
            if mode!="denied"{
                c.Scope+=" mcp:discover mcp:invoke app:inspect"
                c.MCP=map[string][]string{"guard":{"guard_usage"}}
            }
            issuer:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
                if mode=="missing"{json.NewEncoder(w).Encode(struct{claims;Omit []string `json:"mcp_tools,omitempty"`}{c,nil});return}
                tools:=[]string{}
                if mode=="partial"{tools=[]string{"guard/guard_usage","builtin/app_inspect"}}
                json.NewEncoder(w).Encode(struct{claims;Granted []string `json:"mcp_tools"`}{c,tools})
            }))
            defer issuer.Close()
            defer svc.Close()
            v:=&verifier{instance:svc.Instance(),client:*issuer.Client(),endpoint:issuer.URL,
                cfg:Config{Audience:c.Aud,Issuer:c.Iss,Applications:map[string]Application{"guard":{"t","app"}}}}
            g:=gateway{auth:v,service:svc}
            a,err:=v.inspect(context.Background(),"opaque","chat:send")
            if mode=="missing"{
                if err!=unauthorized||b.calls.Load()!=0{t.Fatal("missing per-tool grant accepted",err)}
                return
            }
            if err!=nil{t.Fatal(err)}
            caps,err:=svc.Capabilities(a.sessions)
            if err!=nil||caps.ClientTools!=(mode!="denied"){t.Fatal("wrong tool availability",err)}
            sid,err:=svc.Create(a.sessions);if err!=nil{t.Fatal(err)}
            binding:=randomID()
            send:=func(tools []adapter.HostTool,want int)string{
                body:=map[string]any{"text":"check current state"}
                if tools!=nil{body["tool_binding"]=core.ToolBinding{ID:binding,Tools:tools}}
                raw,_:=json.Marshal(body)
                req:=httptest.NewRequest("POST","/v1/sessions/"+sid+"/messages",bytes.NewReader(raw))
                req.SetPathValue("id",sid)
                req.Header.Set("Idempotency-Key","one")
                if tools!=nil{req.Header.Set("Agenux-Tools","1")}
                out:=httptest.NewRecorder()
                g.send(out,req,a)
                if out.Code!=want{t.Fatalf("status %d, want %d",out.Code,want)}
                var result struct{ID string}
                json.Unmarshal(out.Body.Bytes(),&result)
                return result.ID
            }
            schema:=json.RawMessage(`{"type":"object"}`)
            usage:=adapter.HostTool{Server:"guard",Name:"guard_usage",Scope:"mcp:invoke",Schema:schema}
            inspect:=adapter.HostTool{Server:"builtin",Name:"app_inspect",Scope:"app:inspect",Schema:schema}
            wait,start:=inspect,usage
            wait.Name,start.Name="app_wait","guard_start"
            filtered:=[]adapter.HostTool{usage,inspect}
            send([]adapter.HostTool{usage,inspect,wait,start},403)
            switch mode{
            case "partial":
                send([]adapter.HostTool{usage,inspect,wait},403)
                send([]adapter.HostTool{usage,inspect,start},403)
            case "denied":
                send(filtered,403)
                filtered=nil
            }
            if b.calls.Load()!=0{t.Fatal("rejected catalog reached broker")}
            mid:=send(filtered,202)
            if mid==""||send(filtered,202)!=mid{t.Fatal("unexpected replay")}
            deadline:=time.Now().Add(3*time.Second)
            for{
                events,e:=svc.Events(a.sessions,sid,&core.TextCursor{});if e!=nil{t.Fatal(e)}
                if len(events)>0&&events[len(events)-1].Kind=="done"{break}
                if time.Now().After(deadline){t.Fatal("message did not complete")}
                time.Sleep(time.Millisecond)
            }
            if b.calls.Load()!=1{t.Fatal("execution count",b.calls.Load())}
            if filtered==nil{
                if b.tools!=nil{t.Fatal("chat-only message bound tools")}
            }else if b.tools==nil||len(b.tools.Catalog())!=len(filtered){t.Fatal("wrong catalog at broker")}
        })
    }
}
