package adapter

import (
    "context"
    "encoding/json"
    "fmt"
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

func TestCodexHostBatch(t *testing.T){
    const first=`{"type":"function_call","name":"demo","call_id":"a","arguments":"{}","status":"completed"}`
    const second=`{"type":"function_call","name":"demo","call_id":"b","arguments":"{}","status":"completed"}`
    for _,tt:=range []struct{name,last string;ok bool}{
        {"ordered",second,true},
        {"undeclared",strings.Replace(second,"demo","missing",1),false},
        {"duplicate",first,false},
        {"incomplete",strings.Replace(second,"completed","incomplete",1),false},
        {"non-object",strings.Replace(second,"{}","null",1),false},
    }{
        t.Run(tt.name,func(t *testing.T){
            host:=&hostProbe{}
            round:=0
            tr:=codexTransport(func(req *http.Request)(*http.Response,error){
                round++
                output:=first+","+tt.last
                if round==2{
                    var body struct{Input []struct{Type,Output string;ID string `json:"call_id"`}}
                    if json.NewDecoder(req.Body).Decode(&body)!=nil||len(body.Input)!=5{t.Fatal("bad result sequence")}
                    for n,id:=range []string{"a","b"}{
                        v:=body.Input[3+n]
                        if v.ID!=id||v.Type!="function_call_output"||v.Output!="host-result"{t.Fatal("mismatched response",n)}
                    }
                    output=`{"type":"message","content":[{"type":"output_text","text":"done"}]}`
                }
                data:=`data: {"type":"response.completed","response":{"status":"completed","output":[`+output+`]}}`+"\n\n"
                return &http.Response{StatusCode:200,Header:http.Header{"Content-Type":{"text/event-stream"}},Body:io.NopCloser(strings.NewReader(data))},nil
            })
            _,err:=codexFunctions(context.Background(),"test",[]byte(`[{"role":"user","content":"test"}]`),tr,"fixture",host)
            if tt.ok{
                if err!=nil||host.calls!=2||round!=2{t.Fatal("batch failed",err,host.calls,round)}
            }else if err==nil||host.calls!=0||round!=1{t.Fatal("invalid batch partially executed")}
        })
    }
}

type searchProbe struct{
    calls int
    fail bool
}
func(*searchProbe)Catalog()[]HostTool{
    return []HostTool{{Name:"workspace_search",Server:"builtin",Scope:"workspace:read",Schema:json.RawMessage(`{"type":"object"}`)}}
}
func(h *searchProbe)Call(_ context.Context,name string,params json.RawMessage)(string,error){
    h.calls++
    if name!="workspace_search"{return "",ErrCodexText}
    if h.fail{return "",io.ErrUnexpectedEOF}
    switch string(params){
    case `{"query":"needle","path":"src"}`:
        return `{"text":"{\"files\":[],\"truncated\":true,\"reason\":\"byte_limit\",\"nextCursor\":\"opaque-X\"}","isError":false}`,nil
    case `{"query":"needle","path":"src","cursor":"opaque-X"}`:
        return `{"text":"{\"files\":[\"src/a\"],\"truncated\":false}","isError":false}`,nil
    }
    return "",ErrCodexText
}

func TestWorkspaceSearchGateway(t *testing.T){
    const first=`{"type":"function_call","name":"workspace_search","call_id":"a","arguments":"{\"query\":\"needle\",\"path\":\"src\"}"}`
    const next=`{"type":"function_call","name":"workspace_search","call_id":"b","arguments":"{\"query\":\"needle\",\"path\":\"src\",\"cursor\":\"opaque-X\"}"}`
    for _,fail:=range []bool{false,true}{
        host:=&searchProbe{fail:fail}
        rounds:=0
        tr:=codexTransport(func(req *http.Request)(*http.Response,error){
            rounds++
            var p struct{Instructions string;Input []struct{Output string}}
            if json.NewDecoder(req.Body).Decode(&p)!=nil||len(p.Input)!=2*rounds-1||
                !strings.Contains(p.Instructions,"truncated=true")||!strings.Contains(p.Instructions,"same query and path"){t.Fatal("missing paging context")}
            item:=first
            switch rounds{
            case 1:
                if fail{item+=","+next}
            case 2:
                if !strings.Contains(p.Input[2].Output,"opaque-X"){t.Fatal("missing cursor")}
                item=next
            case 3:
                if !strings.Contains(p.Input[4].Output,"src/a"){t.Fatal("missing final page")}
                item=`{"type":"message","content":[{"type":"output_text","text":"src/a"}]}`
            default:t.Fatal("unexpected retry")
            }
            stream:=`data: {"type":"response.completed","response":{"status":"completed","output":[`+item+`]}}`+"\n\n"
            return &http.Response{StatusCode:200,Header:http.Header{"Content-Type":{"text/event-stream"}},Body:io.NopCloser(strings.NewReader(stream))},nil
        })
        out,err:=codexFunctions(context.Background(),"test",[]byte(`[{"role":"user","content":"search"}]`),tr,"fixture",host)
        if fail{
            if err!=io.ErrUnexpectedEOF||host.calls!=1||rounds!=1||out!=nil{t.Fatal("continued after failed search")}
        }else if err!=nil||host.calls!=2||rounds!=3||!strings.Contains(string(out),"src/a"){t.Fatal("pagination failed",err)}
    }
}

func TestHostToolBudget(t *testing.T){
    for _,mode:=range []string{"summary","extra_call","oversized_batch","empty","truncated","unavailable"}{
        t.Run(mode,func(t *testing.T){
            host:=&hostProbe{}
            rounds:=0
            tr:=codexTransport(func(req *http.Request)(*http.Response,error){
                rounds++
                var p struct{
                    Input []json.RawMessage
                    Tools []json.RawMessage
                    Choice string `json:"tool_choice"`
                    Instructions string
                }
                if json.NewDecoder(req.Body).Decode(&p)!=nil||len(p.Input)!=1+2*host.calls{t.Fatal("unexpected history",rounds)}
                if host.calls>0&&!strings.Contains(string(p.Input[len(p.Input)-1]),"host-result"){t.Fatal("missing last result")}
                if rounds>maxHostCalls+1{t.Fatal("unbounded retry")}
                item:=fmt.Sprintf(`{"type":"function_call","name":"demo","arguments":"{}","call_id":"c%d"}`,rounds)
                if rounds<=maxHostCalls{
                    if p.Choice!="auto"||len(p.Tools)!=1{t.Fatal("missing catalog")}
                    if rounds==maxHostCalls{
                        if !strings.Contains(p.Instructions,"Remaining host calls: 1."){t.Fatal("missing budget warning")}
                        if mode=="oversized_batch"{item+=`,{"type":"function_call","name":"demo","arguments":"{}","call_id":"extra"}`}
                    }
                }else{
                    if p.Tools==nil||len(p.Tools)!=0||p.Choice!="none"||!strings.Contains(p.Instructions,"Never claim health"){t.Fatal("summary allowed tools or lacked evidence constraints")}
                    if mode=="unavailable"{return nil,io.EOF}
                    if mode!="extra_call"{item=`{"type":"message","content":[{"type":"output_text","text":"unverified"}]}`}
                    if mode=="empty"{item=`{"type":"reasoning"}`}
                }
                data:=`data: {"type":"response.completed","response":{"status":"completed","output":[`+item+`]}}`+"\n\n"
                if mode=="truncated"&&rounds>maxHostCalls{data=""}
                return &http.Response{StatusCode:200,Header:http.Header{"Content-Type":{"text/event-stream"}},Body:io.NopCloser(strings.NewReader(data))},nil
            })
            out,err:=codexFunctions(context.Background(),"test",[]byte(`[{"role":"user","content":"打开保护模式，然后启动服务"}]`),tr,"fixture",host)
            want:=maxHostCalls
            if mode=="oversized_batch"{want--}
            if rounds!=maxHostCalls+1||host.calls!=want{t.Fatal("unexpected dispatch",rounds,host.calls)}
            if mode=="summary"||mode=="oversized_batch"{
                if err!=nil||!strings.Contains(string(out),"unverified"){t.Fatal("missing summary",err)}
            }else if err!=ErrHostBudget||len(out)!=0{t.Fatal("unsafe summary",err)}
        })
    }
}
