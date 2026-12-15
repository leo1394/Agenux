package adapter

import (
    "bufio"
    "context"
    "encoding/json"
    "io"
    "time"
    "unicode/utf8"
)

type ToolRequest struct{Name string `json:"name"`;Arguments map[string]any `json:"arguments"`}
type ToolResult struct{Content []map[string]any `json:"content"`;IsError bool `json:"isError,omitempty"`}
type PiUIResponse struct{ID string `json:"id"`;Value string `json:"value,omitempty"`;Cancelled bool `json:"cancelled,omitempty"`}

func RunPiRPC(request *TurnRequest,stdout io.Reader,write func(any)error,forward func(string,string,[]byte)error)error{
    if !validTurn(request){return ErrTurn}
    var err error
    prompt:=func()error{return write(map[string]any{"type":"prompt","message":request.Text,"images":request.Images})};modelPending:=request.Model!=nil;if modelPending{err=write(map[string]string{"type":"set_model","provider":request.Model.Provider,"modelId":request.Model.ID})}else{err=prompt()};if err!=nil{return err}
    scanner:=bufio.NewScanner(io.LimitReader(stdout,33554433));scanner.Buffer(make([]byte,4096),1048576);total:=0
    for scanner.Scan(){line:=scanner.Bytes();total+=len(line);if total>33554432||!utf8.Valid(line){return ErrTurn};var event struct{Type,Command,ID string;Success bool;Data struct{Disposition string}};if json.Unmarshal(line,&event)!=nil{return ErrTurn}
        if err:=forward(event.Type,event.ID,line);err!=nil{return err}
        if modelPending&&event.Type=="response"&&event.Command=="set_model"{if !event.Success{return ErrTurn};modelPending=false;if prompt()!=nil{return ErrTurn}}
        if event.Type=="agent_settled"||event.Type=="response"&&event.Data.Disposition=="handled"{return nil}
    };return ErrTurn
}

func ReadPiTurn(ctx context.Context,request TurnRequest,read func()([]byte,error),send func(any)error,tool func(context.Context,ToolRequest)(ToolResult,error),delta func(string,string)error)(TurnResult,error){
    empty:=TurnResult{}
    var catalog []struct{Name string};json.Unmarshal([]byte(request.Catalog),&catalog);allowed:=map[string]bool{};for _,entry:=range catalog{allowed[entry.Name]=true}
    settled:=false;observed:=&piTaskOutput{cancel:func(){},result:PiReport{Status:"failed"},usage:map[string]float64{}}
    for{
        raw,err:=read();if err!=nil{return empty,err}
        var event struct{Type,ID,Title,Placeholder string;AssistantMessageEvent struct{Type,Delta string};Success *bool;Data struct{Disposition string}};if json.Unmarshal(raw,&event)!=nil{return empty,ErrTurnProtocol}
        if event.Type=="extension_ui_request"{reply:=PiUIResponse{ID:event.ID,Cancelled:true};var input ToolRequest;if event.Title=="agenux:clientTool.call"&&json.Unmarshal([]byte(event.Placeholder),&input)==nil&&allowed[input.Name]&&input.Arguments!=nil&&tool!=nil{callCtx,cancel:=context.WithTimeout(ctx,60*time.Second);result,e:=tool(callCtx,input);cancel();if e==nil&&result.Content!=nil{data,_:=json.Marshal(result);if len(data)<=60000{reply.Value=string(data);reply.Cancelled=false}}};if send(reply)!=nil{return empty,ErrTurn};continue}
        if delta!=nil{switch event.AssistantMessageEvent.Type{case "thinking_start":if delta("thinking","")!=nil{return empty,ErrTurn};case "text_delta":if delta("",event.AssistantMessageEvent.Delta)!=nil{return empty,ErrTurn}}}
        if event.Type=="agenux_turn_complete"{if observed.result.Failure!=""{return empty,ErrTurnProvider};if !settled||event.Success==nil||!*event.Success||ctx.Err()!=nil||observed.result.Failure!=""{return empty,ErrTurnIncomplete};return TurnResult{Text:observed.result.Artifact,Usage:observed.result.Usage},nil}
        if !observed.consume(raw){return empty,ErrTurnProtocol}
        if event.Type=="response"&&event.Data.Disposition=="handled"{settled=true}
        if event.Type=="agent_settled"{settled=true}
    }
}
