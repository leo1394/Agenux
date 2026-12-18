package adapter

import (
    "agenux-cli/internal/session"
    "bytes"
    "encoding/json"
    "io"
    "slices"
    "strings"
    "testing"
)

func TestSystemApplicationCoverage(t *testing.T){
    if len(SystemTypes())!=10{t.Fatal("update the CLI acceptance matrix",SystemTypes())}
    for _,kind:=range SystemTypes(){
        d:=Lookup(kind)
        if !d.Tasks||d.Application().Mode==Disabled||!d.SupportsMedia("text/plain"){t.Fatal(kind)}
        contract:=d.Application()
        expected:=kind=="codex"
        if d.HasHostTools()!=expected||contract.Checkpoint!=expected||contract.Prewarm!=expected{t.Fatal("unexpected consumer capabilities",kind)}
        if kind=="pi"&&!d.ClientTools{t.Fatal("native bridge capabilities must remain independent")}
        if _,err:=d.TextArgs(AstraBaseline,"http://127.0.0.1/v1");err!=nil{t.Fatal(kind,err)}
    }
    if len(builtins)!=len(SystemTypes()){t.Fatal("non-CLI registration")}
}

func TestHeadlessTurn(t *testing.T){
    profiles:=map[string]string{
        "claude-code":"--no-session-persistence","deepseek-harness":"headless","antigravity":"stream-json",
        "grok-build":"--prompt-file","kimi-code":"--prompt","codebuddy":"--print","zcode":"--prompt",
    }
    for kind,marker:=range profiles{
        t.Run(kind,func(t *testing.T){
            d:=Lookup(kind)
            input,err:=d.PrepareInput([]session.TextTurn{
                {Input:"not-for-model",Status:"error"},{Input:"first",Output:"previous answer",Status:"done"},
                {Input:"--resume private prompt",Status:"running"},
            },nil)
            if err!=nil{t.Fatal(err)}
            plan,err:=d.LaunchInput("fixed-model",input)
            if err!=nil||!slices.Contains(plan.Args,marker)||plan.RPC||plan.Executable!="/runtime/"+kind||strings.Contains(strings.Join(plan.Args," "),"private prompt"){t.Fatal("invalid launch",err)}
            var data []byte
            if kind=="grok-build"{
                if plan.Stdin!=nil||len(plan.Files)!=1||plan.Files[0].Path!="/request"{t.Fatal("prompt file")}
                data=plan.Files[0].Data
            }else{
                data,err=io.ReadAll(plan.Stdin);if err!=nil{t.Fatal(err)}
            }
            if !bytes.Contains(data,[]byte("previous answer"))||!bytes.Contains(data,[]byte("private prompt"))||bytes.Contains(data,[]byte("not-for-model")){t.Fatal("history")}
            reply:="hello\n"
            if kind=="antigravity"{
                if !json.Valid(data)||len(plan.Files)!=1{t.Fatal("invalid stream input")}
                reply=`{"event":"init"}
{"event":"step_update"}
{"event":"result","result":{"status":"SUCCESS","response":"hello"}}`
            }
            output:=""
            emit:=func(s string)error{output+=s;return nil}
            if d.ReadTextEvents(strings.NewReader(reply),emit)!=nil||output!="hello"{t.Fatal("reply",output)}
            for _,bad:=range []string{"","\x1b[31m","\xff",strings.Repeat("a",(128<<10)+1)}{
                if d.ReadTextEvents(strings.NewReader(bad),emit)==nil||output!="hello"{t.Fatal("invalid reply")}
            }
            if _,err=d.LaunchInput("--resume",input);err==nil{t.Fatal("option as model")}
            if _,err=d.LaunchInput("model",ModelInput{History:input.History,Files:[]GuestFile{{Path:"/bad"}}});err==nil{t.Fatal("guest file injection")}
            if d.CLI.PromptArgument(){
                if _,err=d.LaunchInput("model",ModelInput{History:make([]byte,128<<10)});err==nil{t.Fatal("oversize argv")}
            }
        })
    }
}
