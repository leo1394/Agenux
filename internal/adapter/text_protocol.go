package adapter

import (
    "agenux-cli/internal/adapter/pi"
    "agenux-cli/internal/adapter/opencode"
    "agenux-cli/internal/session"
    "bufio"
    "bytes"
    "encoding/json"
    "errors"
    "io"
    "strings"
)

type message struct {
    Role string `json:"role"`
    Content string `json:"content"`
}

func conversation(turns []session.TextTurn)[]message{
    out:=[]message{}
    for i,t:=range turns{
        if t.Status=="done"{
            input:=t.Input
            if input==""&&len(t.Attachments)>0{input="[Attachment omitted from history]"}
            out=append(out,message{"user",input},message{"assistant",t.Output})
        }else if i==len(turns)-1{out=append(out,message{"user",t.Input})}
    }
    return out
}

// TextHistory serializes completed turns and exactly one pending user input.
func TextHistory(turns []session.TextTurn)([]byte,error){
    if len(turns)==0||turns[len(turns)-1].Status!="running"{return nil,ErrBinding}
    data,err:=json.Marshal(conversation(turns))
    if err!=nil||len(data)>2<<20{return nil,errors.New("context limit")}
    return data,nil
}

// TextLaunch describes only guest paths and adapter settings. The broker
// controls the host paths, mount permissions, environment and process.
type TextLaunch struct{
    Args []string
    Executable,Packages string
    Env [][2]string
    RPC bool
    Files []GuestFile
    Stdin io.Reader
}

func(d Definition)LaunchInput(model string,input ModelInput)(TextLaunch,error){
    if model==""{return TextLaunch{},ErrProfile}
    var p TextLaunch
    switch d.Text{
    case TextPi:
        p.Executable,p.Packages,p.Args,p.Env=pi.Sandbox(model,len(input.Images)>0)
    case TextOpenCode:
        p.Executable,p.Args,p.Env=opencode.Sandbox(model)
    case TextHeadless:
        if len(input.History)==0||len(input.Images)!=0||len(input.Files)!=0{return p,ErrProfile}
        args,err:=d.TextArgs(model,"");if err!=nil{return p,err}
        p.Executable="/runtime/"+d.Type
        p.Args=append([]string{p.Executable},args...)
        prompt:=promptPrefix+string(input.History)
        if name,data:=d.CLI.Settings(model);name!=""{p.Files=append(p.Files,GuestFile{Path:name,Data:[]byte(data)})}
        if d.CLI.PromptFile(){
            p.Files=[]GuestFile{{Path:"/request",Data:[]byte(prompt)}}
        }else{
            data,ok:=d.CLI.ApplicationInput(prompt);if !ok{return p,ErrProfile}
            p.Stdin=bytes.NewReader(data)
        }
        return p,nil
    default:return TextLaunch{},ErrProfile
    }
    if len(input.Images)>0{
        if d.Text!=TextPi||len(input.Files)!=0{return p,ErrProfile}
        // RPC is interactive. Keep stdin open until the terminal event.
        p.RPC=true
        raw,err:=json.Marshal(map[string]any{"type":"prompt","message":promptPrefix+string(input.History),"images":input.Images})
        if err!=nil{return p,err}
        p.Stdin=bytes.NewReader(append(raw,'\n'))
        return p,nil
    }
    if len(input.Files)>0{
        if d.Text!=TextOpenCode{return p,ErrProfile}
        p.Files=input.Files
        for _,file:=range input.Files{p.Args=append(p.Args,"--file",file.Path)}
    }
    p.Stdin=d.TextInput(input.History)
    return p,nil
}

const promptPrefix="Reply to the final user message in this JSON conversation.\n"
const PiCLIPath=pi.CLIPath

func(d Definition)TextInput(history []byte)io.Reader{
    return io.MultiReader(strings.NewReader(promptPrefix),bytes.NewReader(history))
}

func(d Definition)ReadTextEvents(stdout io.Reader,emit func(string)error)error{
    return d.ReadApplicationEvents(stdout,false,emit)
}

func(d Definition)ReadApplicationEvents(stdout io.Reader,rpc bool,emit func(string)error)error{
    if d.Text==TextHeadless&&!rpc{
        reply,ok:=d.CLI.ApplicationReply(stdout);if !ok{return ErrTurnProvider}
        return emit(reply)
    }
    if d.Text!=TextPi&&d.Text!=TextOpenCode||rpc&&d.Text!=TextPi{return ErrProfile}
    var err error
    total,line:=16<<20,2<<20
    // Pi RPC may echo the user message and its images in lifecycle events.
    if rpc{total,line=64<<20,16<<20}
    scan:=bufio.NewScanner(io.LimitReader(stdout,int64(total)))
    scan.Buffer(nil,line)
    finished:=false
    for scan.Scan(){
        var e struct{
            Type,Command string
            Success bool
            Message struct{Role,StopReason string}
            AssistantMessageEvent struct{Type,Delta string}
            Part struct{Text string}
        }
        if json.Unmarshal(scan.Bytes(),&e)!=nil{return errors.New("invalid agent event")}
        switch e.Type{
        case "response":
            if rpc&&e.Command=="prompt"&&!e.Success{return ErrTurnProvider}
        case "message_end":
            if e.Message.Role=="assistant"&&(e.Message.StopReason=="error"||e.Message.StopReason=="aborted"){return ErrTurnProvider}
        case "message_update":
            if d.Text!=TextPi{return ErrProfile}
            if e.AssistantMessageEvent.Type=="text_delta"{err=emit(e.AssistantMessageEvent.Delta)}
        case "text":if d.Text!=TextOpenCode{return ErrProfile};err=emit(e.Part.Text)
        case "agent_end":if d.Text!=TextPi{return ErrProfile};if rpc{return nil};finished=true
        case "step_finish":if d.Text!=TextOpenCode{return ErrProfile};finished=true
        case "error","tool_use","tool_execution_start":return errors.New("consumer execution refused")
        }
        if err!=nil{return err}
    }
    if scan.Err()!=nil || !finished{return io.ErrUnexpectedEOF}
    return nil
}
