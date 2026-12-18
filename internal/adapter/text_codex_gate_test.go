package adapter

import (
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/session"
    "encoding/base64"
    "encoding/binary"
    "context"
    "encoding/json"
    "io"
    "net/http"
    "net/http/httptest"
    "strings"
    "testing"
)

type codexTransport func(*http.Request)(*http.Response,error)
func(f codexTransport)RoundTrip(req *http.Request)(*http.Response,error){return f(req)}

func TestCodexGateOneTextTurn(t *testing.T){
    calls:=0
    history,_:=json.Marshal(conversation([]session.TextTurn{
        {Status:"done",Input:"first",Output:"reply"},
        {Status:"error",Input:"discard",Output:"unfinished"},
        {Status:"running",Input:"current"},
    }))
    tr:=codexTransport(func(req *http.Request)(*http.Response,error){
        calls++
        if req.URL.String()!="https://api.openai.com/v1/responses"||req.Method!="POST"||req.Header.Get("X-Client-Tag")!=""{t.Fatal("unexpected upstream request")}
        var body struct{Model,ToolChoice string;Input []message;Tools []any;Store *bool;Choice string `json:"tool_choice"`;Previous string `json:"previous_response_id"`}
        if err:=json.NewDecoder(req.Body).Decode(&body);err!=nil{t.Fatal(err)}
        if body.Model!="gpt-6.3-astra"||len(body.Input)!=3||body.Input[0].Content!="first"||body.Input[1].Role!="assistant"||body.Input[2].Content!="current"||
            len(body.Tools)!=0||body.Choice!="none"||body.Store==nil||*body.Store||body.Previous!=""{t.Fatal("isolation failed")}
        return &http.Response{StatusCode:200,Header:http.Header{"Content-Type":{"text/event-stream"}},Body:io.NopCloser(strings.NewReader("data: {\"type\":\"response.completed\"}\n\n"))},nil
    })
    gate:=CodexGate(context.Background(),"gpt-6.3-astra",history,tr)
    send:=func(path,model string)int{
        req:=httptest.NewRequest("POST",path,strings.NewReader(`{"model":"`+model+`","stream":true,"tools":[{"type":"shell"}],"previous_response_id":"foreign","input":"forged","store":true}`))
        req.Header.Set("Authorization","Bearer synthetic")
        req.Header.Set("X-Client-Tag","private")
        res:=httptest.NewRecorder()
        gate.ServeHTTP(res,req)
        return res.Code
    }
    if send("/v1/files","gpt-6.3-astra")!=403||send("/v1/responses","unapproved")!=400||calls!=0{t.Fatal("unexpected access")}
    if send("/v1/responses","gpt-6.3-astra")!=200||send("/v1/responses","gpt-6.3-astra")==200||calls!=1{t.Fatal("duplicate submission")}
}

func TestCodexAudioGate(t *testing.T){
    wav:=make([]byte,48)
    copy(wav,"RIFF");copy(wav[8:],"WAVEfmt ");copy(wav[36:],"data")
    for offset,n:=range map[int]uint32{4:40,16:16,20:65537,24:16000,28:32000,32:1048578,40:4}{binary.LittleEndian.PutUint32(wav[offset:],n)}
    if err:=attachment.Validate("audio/wav",wav);err!=nil{t.Fatal(err)}
    file:=attachment.File{Metadata:attachment.Metadata{ID:"voice",MediaType:"audio/wav",Size:len(wav),SHA256:attachment.Digest(wav)},Data:wav}
    input,err:=Lookup("codex").PrepareInput([]session.TextTurn{{Status:"running",Input:"listen",Attachments:[]string{"voice"}}},[]attachment.File{file})
    if err!=nil{t.Fatal(err)}
    called:=false
    tr:=codexTransport(func(req *http.Request)(*http.Response,error){
        called=true
        var body struct{Input []struct{Content []struct{Type,Text string;URL string `json:"audio_url"`}};Tools []any}
        if json.NewDecoder(req.Body).Decode(&body)!=nil||len(body.Input)!=1||len(body.Input[0].Content)!=2||len(body.Tools)!=0{t.Fatal("unexpected upstream payload")}
        parts:=body.Input[0].Content
        if parts[0].Text!="listen"||parts[1].Type!="input_audio"||parts[1].URL!="data:audio/wav;base64,"+base64.StdEncoding.EncodeToString(wav){t.Fatal("audio changed in transit")}
        return &http.Response{StatusCode:200,Header:http.Header{"Content-Type":{"text/event-stream"}},Body:io.NopCloser(strings.NewReader("data: [DONE]\n\n"))},nil
    })
    req:=httptest.NewRequest("POST","/v1/responses",strings.NewReader(`{"model":"gpt-6.3-astra","stream":true,"input":"untrusted"}`))
    req.Header.Set("Authorization","Bearer synthetic")
    res:=httptest.NewRecorder()
    CodexGate(context.Background(),"gpt-6.3-astra",input.History,tr).ServeHTTP(res,req)
    if !called||res.Code!=200{t.Fatal("audio gate rejected request")}
}

func TestCodexTextOnly(t *testing.T){
    for _,e:=range []string{
        `{"type":"response.output_item.added","item":{"type":"function_call"}}`,
        `{"type":"response.completed","response":{"output":[{"type":"shell_call"}]}}`,
        `{"type":"response.function_call_arguments.delta"}`,
        `{"type":"response.mcp_call.completed"}`,
    }{if safeCodexEvent(e){t.Fatal("tool event accepted")}}
    final:=`{"type":"item.completed","item":{"type":"agent_message","text":"ready"}}`+"\n"
    done:=`{"type":"turn.completed"}`+"\n"
    if text,err:=CodexResult(strings.NewReader(final+done));err!=nil||text!="ready"{t.Fatal(err)}
    for _,in:=range []string{final,done,final+done+final,`{"type":"item.started","item":{"type":"command_execution"}}`+"\n"+final+done,final+`{"type":"turn.failed"}`}{
        if text,err:=CodexResult(strings.NewReader(in));err==nil||text!=""{t.Fatal("unsafe or incomplete reply")}
    }
}

func TestConversationIsolation(t *testing.T){
    history:=conversation([]session.TextTurn{{Input:"prior",Output:"answer",Status:"done"},{Input:"failed",Status:"error"},{Input:"next",Status:"running"}})
    if len(history)!=3 || history[1].Role!="assistant" || history[2].Content!="next"{t.Fatal("incorrect model history")}
    if len(conversation([]session.TextTurn{{Input:"fresh",Status:"running"}}))!=1{t.Fatal("context leak")}
}

func TestCodexMetadataNoticeStillRequiresCompletedTurn(t *testing.T){
    const notice="Model metadata for `gpt-6.3-astra` not found. Defaulting to fallback metadata; this can degrade performance and cause issues."
    const final=`{"type":"item.completed","item":{"type":"agent_message","text":"ready"}}`+"\n"
    const done=`{"type":"turn.completed"}`+"\n"
    event:=func(msg string)string{
        raw,_:=json.Marshal(map[string]any{"type":"item.completed","item":map[string]string{"type":"error","message":msg}})
        return string(raw)+"\n"
    }
    if text,err:=CodexResult(strings.NewReader(event(notice)+final+done));err!=nil||text!="ready"{t.Fatal("metadata notice discarded completed turn")}
    for _,data:=range []string{event(notice)+done,event(notice)+final,event(notice+" failed")+final+done,event("permission denied")+final+done,event(notice)+final+`{"type":"turn.failed"}`}{
        if text,err:=CodexResult(strings.NewReader(data));err==nil||text!=""{t.Fatal("failed CLI returned success")}
    }
}
