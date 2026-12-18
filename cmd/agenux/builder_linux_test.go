package main

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/consumerstats"
    "encoding/json"
    "io"
    "net/http"
    "net/http/httputil"
    "net/url"
    "os"
    "strconv"
    "strings"
    "sync/atomic"
    "testing"
    "time"
)

// Only the opt-in Linux acceptance binary uses a scripted model. The
// production command, authorization path and sandbox worker run unmodified.
func TestMain(m *testing.M){
    if os.Getenv("AGENUX_TEST_ROUTED")=="synthetic"&&len(os.Args)>=3&&os.Args[1]=="consumer"&&(os.Args[2]=="start"||os.Args[2]=="pool-worker"){
        http.DefaultTransport=acceptanceModel{}
        main();return
    }
    if len(os.Args)==4&&os.Args[1]=="consumer"&&os.Args[2]=="codex-worker"{main();return}
    os.Exit(m.Run())
}

type acceptanceModel struct{}

func TestBuilderRoutingResource(t *testing.T){
    if os.Getenv("AGENUX_TEST_ROUTED")!="synthetic"{t.Skip("run via acceptance/routing.py")}
    http.DefaultTransport=acceptanceModel{}
    if err:=serveConsumer("resource.json");err!=nil{t.Fatal(err)}
}

// Opt-in external probes have a per-process hard ceiling. Count before
// sending, including transport failures. Never log headers or payloads.
type limitedProbe struct{
    transport http.RoundTripper
    sent atomic.Int32
    limit int32
}
func(p *limitedProbe)RoundTrip(r *http.Request)(*http.Response,error){
    n:=p.sent.Add(1)
    if n>p.limit||r.Method!="POST"||r.URL.String()!="https://api.openai.com/v1/responses"{return nil,adapter.ErrCodexText}
    name:="request-"+strconv.Itoa(int(n))
    if err:=os.WriteFile(name,[]byte(strconv.FormatInt(consumerstats.WarmHits.Load(),10)),0600);err!=nil{return nil,err}
    res,err:=p.transport.RoundTrip(r)
    if err==nil{os.WriteFile(name+".status",[]byte(strconv.Itoa(res.StatusCode)),0600)}
    return res,err
}

func(acceptanceModel)RoundTrip(req *http.Request)(*http.Response,error){
    var body struct{Input,Tools,Text json.RawMessage}
    if json.NewDecoder(req.Body).Decode(&body)!=nil{return nil,adapter.ErrCodexText}
    guard:=os.Getenv("AGENUX_TEST_GUARD_SOURCE")!=""
    if !guard&&!strings.Contains(string(body.Input),"alpha"){return nil,adapter.ErrCodexText}
    if os.Getenv("AGENUX_TEST_ROUTED")=="synthetic"{
        if _,err:=os.Stat("observe");err==nil{
            f,err:=os.OpenFile("model-count",os.O_CREATE|os.O_APPEND|os.O_WRONLY,0600)
            if err!=nil{return nil,err}
            _,err=f.WriteString("x")
            f.Close()
            if err!=nil{return nil,err}
            if _,err=os.Stat("hold");err==nil{
                if err=waitForRelease(req);err!=nil{return nil,err}
            }
        }
    }
    if strings.Contains(string(body.Text),"operation_intent"){
        var input string
        var review struct{Operation,Current string}
        if json.Unmarshal(body.Input,&input)!=nil||json.Unmarshal([]byte(input),&review)!=nil||
            review.Operation!="workspace_create"||strings.TrimSpace(review.Current)!="Create alpha.txt containing exactly alpha-data"{return nil,adapter.ErrCodexText}
        reply:=`{"status":"completed","output":[{"type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"{\"kind\":\"direct\",\"targets\":[\"alpha.txt\",\"alpha-data\"]}"}]}]}`
        return &http.Response{StatusCode:200,Header:http.Header{"Content-Type":{"application/json"}},Body:io.NopCloser(strings.NewReader(reply))},nil
    }
    if phase:=os.Getenv("AGENUX_TEST_REVOKE");phase!=""{
        log,err:=os.OpenFile("calls",os.O_CREATE|os.O_APPEND|os.O_WRONLY,0600)
        if err!=nil{return nil,err}
        _,err=log.WriteString("1")
        if log.Close()!=nil||err!=nil{return nil,adapter.ErrCodexText}
        if phase=="queue"{
            if err=waitForRelease(req);err!=nil{return nil,err}
        }
    }
    data:=`event: response.created
data: {"type":"response.created","response":{"id":"resp_local","status":"in_progress","output":[]}}

event: response.output_item.added
data: {"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_local","role":"assistant","status":"in_progress","content":[]}}

event: response.output_text.delta
data: {"type":"response.output_text.delta","item_id":"msg_local","output_index":0,"content_index":0,"delta":"alpha-ok"}

event: response.output_item.done
data: {"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_local","role":"assistant","status":"completed","content":[{"type":"output_text","text":"alpha-ok","annotations":[]}]}}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_local","status":"completed","output":[{"type":"message","id":"msg_local","role":"assistant","status":"completed","content":[{"type":"output_text","text":"alpha-ok","annotations":[]}]}]}}`
    if guard{
        text:=string(body.Input)
        idx:=strings.LastIndex(text,"P003-")
        if idx<0{return nil,adapter.ErrCodexText}
        label:=""
        for _,key:=range []string{"A","B","MCP","CANCEL","REFRESH"}{
            if strings.HasPrefix(text[idx:],"P003-"+key){label=key;break}
        }
        if label==""{return nil,adapter.ErrCodexText}
        if label=="A"||label=="CANCEL"{
            delay:=8*time.Second
            if label=="CANCEL"{delay=25*time.Second}
            select{case <-req.Context().Done():return nil,req.Context().Err();case <-time.After(delay):}
        }
        data=strings.ReplaceAll(data,"alpha-ok","P003-"+label+"-OK")
        if label=="MCP"&&!strings.Contains(text[idx:],"function_call_output"){
            data=`data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"function_call","call_id":"c1","name":"guard_usage","arguments":"{}","status":"completed"}]}}`
        }
    }else if strings.Contains(string(body.Tools),"workspace_create"){
        if !strings.Contains(string(body.Input),"function_call_output"){
            data=`data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"function_call","call_id":"c1","name":"workspace_create","arguments":"{\"path\":\"alpha.txt\",\"text\":\"alpha-data\"}","status":"completed"}]}}`
        }else if !strings.Contains(string(body.Input),"9f7c1debd8eb3c90746cc106b848758aee5cc743c822332989f73a59240c8c61"){return nil,adapter.ErrCodexText}
    }else if strings.Contains(string(body.Tools),"workspace_read"){
        if !strings.Contains(string(body.Input),"function_call_output"){
            data=`data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"function_call","call_id":"c1","name":"workspace_read","arguments":"{\"path\":\"alpha.txt\"}","status":"completed"}]}}`
        }else if !strings.Contains(string(body.Input),"alpha-data"){return nil,adapter.ErrCodexText}
    }
    return &http.Response{StatusCode:200,Header:http.Header{"Content-Type":{"text/event-stream"}},Body:io.NopCloser(strings.NewReader(data+"\n\n"))},nil
}

func waitForRelease(r *http.Request)error{
    if err:=os.WriteFile("held",nil,0600);err!=nil{return err}
    until:=time.Now().Add(110*time.Second)
    for{
        if _,err:=os.Stat("release");err==nil{return nil}
        if time.Now().After(until)||r.Context().Err()!=nil{return adapter.ErrCodexText}
        time.Sleep(25*time.Millisecond)
    }
}

// The proxy holds the original result until the driver has checked slot B.
// In the replay case the first upstream acknowledgement is deliberately lost.
func TestBuilderResource(t *testing.T){
    addr:=os.Getenv("AGENUX_TEST_GATEWAY")
    if addr==""{t.Skip("run via acceptance/builder.py")}
    api:=os.Getenv("AGENUX_TEST_API")
    if os.Getenv("AGENUX_TEST_GUARD_SOURCE")!=""{
        serveGuardFixture(t,addr,api)
        return
    }
    if !strings.HasPrefix(addr,"127.0.0.1:")||!strings.HasPrefix(api,"127.0.0.1:"){t.Fatal("loopback only")}
    upstream,err:=url.Parse("http://"+api);if err!=nil{t.Fatal(err)}
    proxy:=httputil.NewSingleHostReverseProxy(upstream)
    proxy.Transport=&http.Transport{}
    var first atomic.Bool
    result:=func(path string)bool{return strings.HasSuffix(path,"/result")}
    // A long approval must occur before the SDK signs the result. Holding
    // a signed request in transit instead tests the 60-second DPoP window.
    delayClaim:=os.Getenv("AGENUX_TEST_DELAY_CLAIM")=="1"
    proxy.ModifyResponse=func(r *http.Response)error{
        if delayClaim&&strings.HasSuffix(r.Request.URL.Path,"/claim")&&r.StatusCode==200{
            return waitForRelease(r.Request)
        }
        if result(r.Request.URL.Path)&&(r.StatusCode==401||r.StatusCode==403){
            return os.WriteFile("denied",[]byte(r.Status),0600)
        }
        if result(r.Request.URL.Path)&&r.StatusCode==200{
            if first.CompareAndSwap(false,true){
                if err:=os.WriteFile("ack",nil,0600);err!=nil{return err}
                if os.Getenv("AGENUX_TEST_DROP")=="1"{r.StatusCode=503;r.Status="503 Service Unavailable"}
            }else{return os.WriteFile("retry",nil,0600)}
        }
        return nil
    }
    handler:=http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        if !delayClaim&&result(r.URL.Path)&&waitForRelease(r)!=nil{w.WriteHeader(504);return}
        proxy.ServeHTTP(w,r)
    })
    if mode:=os.Getenv("AGENUX_TEST_LIVE_PROBE");mode!=""{
        limit:=int32(1)
        if mode=="live-read"{limit=2}else if mode!="live-text"{t.Fatal("invalid probe")}
        tr:=http.DefaultTransport.(*http.Transport).Clone()
        tr.DisableKeepAlives=true
        http.DefaultTransport=&limitedProbe{transport:tr,limit:limit}
    }else{http.DefaultTransport=acceptanceModel{}}
    go func(){
        s:=&http.Server{Addr:addr,Handler:handler,ReadHeaderTimeout:5*time.Second}
        if s.ListenAndServeTLS("cert.pem","key.pem")!=nil{os.Exit(2)}
    }()
    if err:=serveConsumer("resource.json");err!=nil{t.Fatal(err)}
}
