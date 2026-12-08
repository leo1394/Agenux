//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/adapter"
    "context"
    "encoding/json"
    "fmt"
    "io"
    "net/http"
    "net/http/httptest"
    "strings"
    "testing"
    "time"
)
func ocMessage(id,role,text string)map[string]any{return map[string]any{"info":map[string]any{"id":id,"sessionID":"ses_fixture","role":role,"finish":"stop","time":map[string]int64{"completed":1}},"parts":[]map[string]string{{"sessionID":"ses_fixture","messageID":id,"type":"text","text":text}}}}
func TestOpenCodeSameSessionSendHistoryAndCatalog(t *testing.T){
    prompts:=0;rows:=[]map[string]any{}
    server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        user,pass,ok:=r.BasicAuth();if !ok||user!="agenux"||pass!="private"||r.URL.Query().Get("directory")!="/project"{t.Error("binding/auth lost");w.WriteHeader(403);return}
        switch r.URL.Path{
        case "/session/ses_fixture":json.NewEncoder(w).Encode(map[string]string{"id":"ses_fixture","directory":"/project"})
        case "/session/ses_fixture/message":
            if r.Method=="GET"{json.NewEncoder(w).Encode(rows);return};if r.Method!="POST"{t.Error("unexpected mutation");return};prompts++
            var body struct{Parts []struct{Type,Text string};Model struct{ProviderID,ModelID string}};if json.NewDecoder(r.Body).Decode(&body)!=nil||len(body.Parts)!=1||body.Parts[0].Text!="fixed"||body.Model.ProviderID!="fixture"||body.Model.ModelID!="m"{t.Error("prompt mapping")}
            rows=append(rows,ocMessage(fmt.Sprintf("msg_%03d",prompts*2-1),"user","fixed"),ocMessage(fmt.Sprintf("msg_%03d",prompts*2),"assistant",fmt.Sprintf("reply-%d",prompts)));json.NewEncoder(w).Encode(rows[len(rows)-1])
        case "/provider":fmt.Fprint(w,`{"all":[{"id":"fixture","apiKey":"NEVER_RETURN","models":{"m":{"id":"m","name":"Model"}}}],"connected":["fixture"],"default":{"fixture":"m"}}`)
        case "/skill","/command":fmt.Fprint(w,`[{"name":"fixture","description":"Safe","location":"NEVER_RETURN","content":"NEVER_RETURN","template":"NEVER_RETURN"}]`)
        case "/agent":fmt.Fprint(w,`[{"name":"build","description":"Build","mode":"primary","prompt":"NEVER_RETURN"}]`)
        default:t.Error("unexpected endpoint",r.URL.Path);w.WriteHeader(404)
        }
    }));defer server.Close();api:=newOpenCodeAPI(server.URL,"private","/project");ctx:=context.Background()
    for i:=1;i<=2;i++{reply,err:=api.turn(ctx,"ses_fixture",PiTurnRequest{Text:"fixed",Catalog:"[]",Model:&PiModel{Provider:"fixture",ID:"m"}});if err!=nil||reply.Text!=fmt.Sprintf("reply-%d",i){t.Fatal(reply,err)}}
    page,err:=api.history(ctx,"ses_fixture",nil);if err!=nil||len(page.Messages)!=4||page.Messages[3].Text!="reply-2"{t.Fatal(page,err)}
    cursor:=2;page,err=api.history(ctx,"ses_fixture",&cursor);if err!=nil||len(page.Messages)!=2||page.Messages[1].Text!="reply-1"{t.Fatal(page,err)}
    catalog,err:=api.catalog(ctx);if err!=nil{t.Fatal(err)};raw,_:=json.Marshal(catalog);if strings.Contains(string(raw),"NEVER_RETURN")||!strings.Contains(string(raw),`"provider":"fixture"`){t.Fatal("unsafe/incomplete catalog")}
    if prompts!=2{t.Fatal("unexpected requests",prompts)}
}
func TestOpenCodeRejectsBindingAndProviderFailure(t *testing.T){
    for _,kind:=range []string{"binding","provider","message"}{t.Run(kind,func(t *testing.T){posts:=0;s:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){if strings.HasSuffix(r.URL.Path,"/message"){posts++;m:=ocMessage("msg_1","assistant","bad");if kind=="provider"{m["info"].(map[string]any)["error"]=map[string]string{"message":"secret"}}else{m["info"].(map[string]any)["sessionID"]="ses_foreign"};json.NewEncoder(w).Encode(m);return};dir:="/project";if kind=="binding"{dir="/foreign"};json.NewEncoder(w).Encode(map[string]string{"id":"ses_fixture","directory":dir})}));defer s.Close();_,err:=newOpenCodeAPI(s.URL,"private","/project").turn(context.Background(),"ses_fixture",PiTurnRequest{Text:"fixed",Catalog:"[]"});if err==nil{t.Fatal("failure accepted")};if kind=="binding"&&(err!=adapter.ErrBinding||posts!=0){t.Fatal("binding did not fence prompt",err,posts)}})}
}
func TestOpenCodeCancellationAndNoRedirect(t *testing.T){
    s:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){if r.URL.Path=="/wait"{<-r.Context().Done();return};http.Redirect(w,r,"/unexpected",302)}));defer s.Close();api:=newOpenCodeAPI(s.URL,"private","/project")
    if api.call(context.Background(),"GET","/redirect",nil,new(any))==nil{t.Fatal("redirect accepted")};ctx,cancel:=context.WithTimeout(context.Background(),30*time.Millisecond);defer cancel();if api.call(ctx,"GET","/wait",nil,new(any))==nil{t.Fatal("cancellation ignored")}
}

func TestOpenCodeHistoryPageBoundsAndForeignParts(t *testing.T){
    rows:=[]map[string]any{};for i:=0;i<45;i++{rows=append(rows,ocMessage(fmt.Sprintf("msg_%03d",i),"assistant","fixed"))}
    s:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){if strings.HasSuffix(r.URL.Path,"/message"){json.NewEncoder(w).Encode(rows)}else{fmt.Fprint(w,`{"id":"ses_fixture","directory":"/project"}`)}}));defer s.Close();api:=newOpenCodeAPI(s.URL,"private","/project")
    page,err:=api.history(context.Background(),"ses_fixture",nil);if err!=nil||len(page.Messages)!=40||page.Next==nil||*page.Next!=5{t.Fatal("page limit",page.Next,err)}
    page,err=api.history(context.Background(),"ses_fixture",page.Next);if err!=nil||len(page.Messages)!=5||page.Next!=nil{t.Fatal("earlier page",err)}
    before:=46;if _,err=api.history(context.Background(),"ses_fixture",&before);err!=adapter.ErrHistory{t.Fatal("invalid cursor accepted",err)}
    rows[0]["parts"].([]map[string]string)[0]["sessionID"]="ses_foreign";if _,err=api.history(context.Background(),"ses_fixture",nil);err!=adapter.ErrHistory{t.Fatal("foreign part accepted",err)}
}
func TestOpenCodeBrokerRequestRejectsMixedCapabilities(t *testing.T){
    for _,r:=range []OpenCodeRequest{{Method:"shell"},{Method:"send"},{Method:"catalog",Turn:&PiTurnRequest{}},{Method:"history",Before:func()*int{n:=-1;return &n}()},{Method:"send",Turn:&PiTurnRequest{Text:"fixed",Catalog:`[{"name":"clientTool"}]`}}}{if validOpenCodeRequest(&r){t.Fatal("invalid request accepted",r.Method)}}
    for _,r:=range []OpenCodeRequest{{Method:"catalog"},{Method:"history"},{Method:"send",Turn:&PiTurnRequest{Text:"fixed",Catalog:"[]"}}}{if !validOpenCodeRequest(&r){t.Fatal("valid operation rejected",r.Method)}}
}

func TestOpenCodeTurnCancellationAbortsExactSession(t *testing.T){
    entered:=make(chan struct{});aborted:=make(chan struct{},1)
    s:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){switch r.URL.Path{case "/session/ses_fixture":fmt.Fprint(w,`{"id":"ses_fixture","directory":"/project"}`);case "/session/ses_fixture/message":io.Copy(io.Discard,r.Body);close(entered);<-r.Context().Done();case "/session/ses_fixture/abort":aborted<-struct{}{};fmt.Fprint(w,"true");default:t.Error("unexpected cancellation path");w.WriteHeader(404)}}));defer s.Close()
    ctx,cancel:=context.WithCancel(context.Background());defer cancel();done:=make(chan error,1);go func(){_,err:=newOpenCodeAPI(s.URL,"private","/project").turn(ctx,"ses_fixture",PiTurnRequest{Text:"fixed",Catalog:"[]"});done<-err}()
    select{case <-entered:case <-time.After(time.Second):t.Fatal("prompt not entered")};cancel()
    select{case err:=<-done:if err!=context.Canceled{t.Fatal("cancel result",err)};case <-time.After(3*time.Second):t.Fatal("cancel stalled")}
    select{case <-aborted:default:t.Fatal("native abort missing")}
}

func TestOpenCodeCreationRejectsMissingContext(t *testing.T){
    if _,err:=createOpenCode(nil,adapter.Plan{},nil);err!=ErrPlan{t.Fatal("missing context",err)}
}
