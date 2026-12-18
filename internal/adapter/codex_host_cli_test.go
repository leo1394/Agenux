package adapter

import (
    "agenux-cli/internal/session"
    "context"
    "encoding/json"
    "io"
    "net/http"
    "net/http/httptest"
    "os"
    "os/exec"
    "path/filepath"
    "strings"
    "testing"
    "time"
)

// The native CLI only sees the final SSE stream. All upstream responses and
// host operations here are local fixtures, including the credential.
func TestCodexNativeHostGate(t *testing.T){
    binary:=os.Getenv("AGENUX_TEST_CODEX_CLI")
    if binary==""{t.Skip("set AGENUX_TEST_CODEX_CLI to an absolute CLI path")}
    if !filepath.IsAbs(binary){t.Fatal("expected an absolute Codex CLI path")}
    ctx,cancel:=context.WithTimeout(context.Background(),3*time.Minute)
    defer cancel()
    const prompt="打开安全模式 然后启动服务"
    d:=Lookup("codex")
    in,err:=d.PrepareInput([]session.TextTurn{{Input:prompt,Status:"running"}},nil)
    if err!=nil{t.Fatal(err)}
    host:=&hostProbe{}
    tr:=codexTransport(func(r *http.Request)(*http.Response,error){
        var p struct{Input []json.RawMessage;Tools []struct{Name string}}
        if json.NewDecoder(r.Body).Decode(&p)!=nil||len(p.Input)==0||len(p.Tools)!=1||p.Tools[0].Name!="demo"||!strings.Contains(string(p.Input[0]),prompt){return nil,ErrCodexText}
        stream:=`data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"function_call","call_id":"c1","name":"demo","arguments":"{}","status":"completed"}]}}`+"\n\n"
        if len(p.Input)>1{
            if !strings.Contains(string(p.Input[len(p.Input)-1]),"host-result"){return nil,ErrCodexText}
            if delay:=os.Getenv("AGENUX_TEST_CODEX_DELAY");delay!=""{
                wait,e:=time.ParseDuration(delay);if e!=nil{return nil,e}
                select{case <-time.After(wait):case <-r.Context().Done():return nil,r.Context().Err()}
            }
            stream=`event: response.created
data: {"type":"response.created","response":{"id":"resp_local","status":"in_progress","output":[]}}

event: response.output_item.added
data: {"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_local","role":"assistant","status":"in_progress","content":[]}}

event: response.output_text.delta
data: {"type":"response.output_text.delta","item_id":"msg_local","output_index":0,"content_index":0,"delta":"fixture-response"}

event: response.output_item.done
data: {"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_local","role":"assistant","status":"completed","content":[{"type":"output_text","text":"fixture-response","annotations":[]}]}}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_local","status":"completed","output":[{"type":"message","id":"msg_local","role":"assistant","status":"completed","content":[{"type":"output_text","text":"fixture-response","annotations":[]}]}]}}

`
        }
        return &http.Response{StatusCode:200,Header:http.Header{"Content-Type":{"text/event-stream"}},Body:io.NopCloser(strings.NewReader(stream))},nil
    })
    server:=httptest.NewServer(CodexHostGate(ctx,AstraBaseline,in.History,tr,host))
    defer server.Close()
    base:=server.URL+"/v1"
    args,err:=d.TextArgs(AstraBaseline,base);if err!=nil{t.Fatal(err)}
    cmd:=exec.CommandContext(ctx,binary,args...)
    cmd.Dir=t.TempDir()
    cmd.Env=[]string{"PATH=/usr/bin:/bin","HOME="+cmd.Dir,"CODEX_HOME="+cmd.Dir,"OPENAI_BASE_URL="+base,"OPENAI_API_KEY=synthetic","CODEX_API_KEY=synthetic"}
    cmd.Stdin=strings.NewReader("Respond to the current application message.\n")
    out,err:=cmd.Output()
    server.Close()
    if err!=nil{
        t.Fatalf("native CLI: %v (calls %d)",err,host.calls)
    }
    text,err:=CodexResult(strings.NewReader(string(out)))
    if err!=nil||text!="fixture-response"||host.calls!=1{t.Fatalf("unexpected CLI events, err=%v calls=%d",err,host.calls)}
}
