package adapter

import (
    "context"
    "encoding/json"
    "io"
    "net/http"
    "strings"
    "testing"
)

type hostProbe struct{calls int}
func(*hostProbe)Catalog()[]HostTool{return []HostTool{{Name:"demo",Schema:json.RawMessage(`{"type":"object"}`)}}}
func(h *hostProbe)Call(_ context.Context,name string,params json.RawMessage)(string,error){
    if name!="demo"||string(params)!="{}"{return "",ErrCodexText}
    h.calls++
    return "host-result",nil
}

func TestCodexHostFunctions(t *testing.T){
    for _,name:=range []string{"demo","unknown","incomplete"}{
        host:=&hostProbe{}
        steps:=0
        transport:=codexTransport(func(r *http.Request)(*http.Response,error){
            steps++
            payload,_:=io.ReadAll(r.Body)
            if !strings.Contains(string(payload),`"name":"demo"`){t.Fatal("missing declared function")}
            item:=`{"type":"function_call","call_id":"c1","name":"`+name+`","arguments":"{}"}`
            if steps>1{
                if !strings.Contains(string(payload),"host-result")||!strings.Contains(string(payload),"function_call_output"){t.Fatal("missing call result")}
                item=`{"type":"message","content":[{"type":"output_text","text":"done"}]}`
            }
            stream:=`data: {"type":"response.completed","response":{"status":"completed","output":[`+item+`]}}`+"\n\n"
            if name=="incomplete"{stream=`data: {"type":"response.function_call_arguments.delta"}`+"\n\n"}
            return &http.Response{StatusCode:200,Header:http.Header{"Content-Type":{"text/event-stream"}},Body:io.NopCloser(strings.NewReader(stream))},nil
        })
        out,err:=codexFunctions(context.Background(),"test",[]byte(`[{"role":"user","content":"test"}]`),transport,"test",host)
        if name=="demo"{
            if err!=nil||host.calls!=1||steps!=2||!strings.Contains(string(out),"done")||strings.Contains(string(out),"function_call"){t.Fatal("gateway",err,host.calls,steps)}
        }else if err==nil||host.calls!=0{t.Fatal("unexpected execution",name)}
    }
}
