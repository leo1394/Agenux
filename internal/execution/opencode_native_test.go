//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/execution/process"
    "agenux-cli/internal/adapter"
    "context"
    "encoding/json"
    "fmt"
    "net/http"
    "net/http/httptest"
    "os"
    "path/filepath"
    "strings"
    "sync/atomic"
    "testing"
    "time"
)

// Opt in with the pinned installed runtime. Empty HOME and a loopback mock
// provider ensure this test never uses operator credentials or a paid model.
func TestPinnedOpenCodeConversation(t *testing.T){
    binary:=os.Getenv("AGENUX_TEST_OPENCODE");if binary==""{t.Skip("explicit pinned native runtime only")};if !filepath.IsAbs(binary){t.Fatal("absolute binary required")}
    var calls atomic.Int32;var contextSeen atomic.Bool
    provider:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        var body struct{Messages []struct{Role string;Content json.RawMessage}}
        if json.NewDecoder(r.Body).Decode(&body)!=nil{t.Error("provider request");w.WriteHeader(400);return}
        n:=calls.Add(1);for _,m:=range body.Messages{if m.Role=="assistant"&&strings.Contains(string(m.Content),"NATIVE_REPLY_1"){contextSeen.Store(true)}}
        if n>2{t.Error("unexpected provider retry");w.WriteHeader(400);return}
        w.Header().Set("Content-Type","text/event-stream")
        fmt.Fprintf(w,"data: {\"id\":\"chat-fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"NATIVE_REPLY_%d\"},\"finish_reason\":null}]}\n\n",n)
        fmt.Fprint(w,"data: {\"id\":\"chat-fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":2,\"total_tokens\":4}}\n\ndata: [DONE]\n\n")
    }));defer provider.Close()
    root,err:=filepath.EvalSymlinks(t.TempDir());if err!=nil{t.Fatal(err)};config:=map[string]any{"autoupdate":false,"share":"disabled","snapshot":false,"agent":map[string]any{"title":map[string]bool{"disable":true},"summary":map[string]bool{"disable":true}},"model":"fixture/test","small_model":"fixture/test","disabled_providers":[]string{"opencode"},"provider":map[string]any{"fixture":map[string]any{"npm":"@ai-sdk/openai-compatible","name":"Fixture","options":map[string]string{"baseURL":provider.URL+"/v1","apiKey":"synthetic"},"models":map[string]any{"test":map[string]any{"name":"Test","limit":map[string]int{"context":16000,"output":1000}}}}}}
    raw,_:=json.Marshal(config)
    plan:=adapter.Plan{Executable:binary,Directory:root,Environment:[]string{"HOME="+root,"XDG_DATA_HOME="+root+"/data","XDG_CONFIG_HOME="+root+"/config","XDG_CACHE_HOME="+root+"/cache","PATH=/usr/bin:/bin","OPENCODE_DISABLE_MODELS_FETCH=true","OPENCODE_CONFIG_CONTENT="+string(raw)}}
    ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
    id,err:=process.CreateOpenCode(ctx,plan,nil);if err!=nil{t.Fatal("native create",err)};plan.NativeID=id
    for i:=1;i<=2;i++{
        err=process.WithOpenCode(ctx,plan,nil,func(ctx context.Context,endpoint,password string)error{
            api:=adapter.NewOpenCodeAPI(endpoint,password,root);reply,e:=api.Turn(ctx,id,PiTurnRequest{Text:"Reply with fixed synthetic response. Do not use tools.",Catalog:"[]",Model:&PiModel{Provider:"fixture",ID:"test"}});if e!=nil{return e};if reply.Text!=fmt.Sprintf("NATIVE_REPLY_%d",i){t.Error("wrong native reply")};return nil
        });if err!=nil{t.Fatal("native turn",i,err)}
    }
    err=process.WithOpenCode(ctx,plan,nil,func(ctx context.Context,endpoint,password string)error{
        api:=adapter.NewOpenCodeAPI(endpoint,password,root);page,e:=api.History(ctx,id,nil);if e!=nil{return e};if len(page.Messages)!=4||page.Messages[3].Text!="NATIVE_REPLY_2"{t.Error("native history not retained",len(page.Messages))};catalog,e:=api.Catalog(ctx);if e!=nil{return e};encoded,_:=json.Marshal(catalog);if !strings.Contains(string(encoded),`"provider":"fixture"`){t.Error("configured model missing")};return nil
    });if err!=nil{t.Fatal("native read",err)};if calls.Load()!=2||!contextSeen.Load(){t.Fatal("same native context not retained",calls.Load(),contextSeen.Load())}
}
