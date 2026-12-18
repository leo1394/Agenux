package adapter

import (
    "context"
    "encoding/json"
    "io"
    "net/http"
    "strings"
    "testing"
    "time"
)

func TestIntentReviewerIsolation(t *testing.T){
    const current="赶紧按照要求执行服务"
    const prior="请启动已经选中的服务"
    for _,tc:=range []struct{response,want string}{
        {`{"kind":"continuation","targets":["selected"]}`,"continuation"},
        {`{"kind":"ask","targets":[]}`,"ask"},
        {`{"kind":"deny","targets":[]}`,"deny"},
        {`{"kind":"deny","kind":"direct","targets":["selected"]}`,""},
        {`{"kind":"direct","targets":["selected"],"reason":"trust me"}`,""},
        {`{"kind":"direct","targets":null}`,""},
        {"unavailable",""},{"tool",""},{"refusal",""},{"incomplete",""},
    }{
        tr:=codexTransport(func(r *http.Request)(*http.Response,error){
            deadline,ok:=r.Context().Deadline()
            if !ok||time.Until(deadline)>12*time.Second||r.URL.String()!="https://api.openai.com/v1/responses"{t.Fatal("unbounded reviewer")}
            var p struct{
                Input,Instructions string
                Tools []any
                Store,Stream bool
                Choice string `json:"tool_choice"`
                Text struct{Format struct{Type string;Strict bool}}
            }
            var data map[string]any
            if json.NewDecoder(r.Body).Decode(&p)!=nil||p.Tools==nil||len(p.Tools)!=0||p.Store||p.Stream||p.Choice!="none"||
                p.Text.Format.Type!="json_schema"||!p.Text.Format.Strict||p.Instructions!=reviewPolicy||
                json.Unmarshal([]byte(p.Input),&data)!=nil||len(data)!=3||data["operation"]!="guard_start"||data["current"]!=current||
                data["prior"].([]any)[0]!=prior{t.Fatal("bad isolated request")}
            if tc.response=="unavailable"{return nil,io.EOF}
            item:=map[string]any{"role":"assistant","type":"message","status":"completed","content":[]any{map[string]string{"type":"output_text","text":tc.response}}}
            if tc.response=="tool"{item["type"]="function_call"}
            if tc.response=="refusal"{item["content"]=[]any{map[string]string{"type":"refusal"}}}
            status:="completed"
            if tc.response=="incomplete"{status="incomplete"}
            body,_:=json.Marshal(map[string]any{"status":status,"output":[]any{item}})
            return &http.Response{StatusCode:200,Header:http.Header{"Content-Type":{"application/json"}},Body:io.NopCloser(strings.NewReader(string(body)))},nil
        })
        got:=intentReviewer("model",tr,"Bearer fixture")(context.Background(),"guard_start",current,[]string{prior})
        if got.Kind!=tc.want{t.Fatal("unsafe finding",tc.response)}
    }
}
