//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/adapter"
    "bytes"
    "context"
    "encoding/json"
    "io"
    "net"
    "net/http"
    "net/url"
    "sort"
    "strings"
    "time"
)

// This API is only used with the private, randomly authenticated service owned
// by the execution broker. No caller may supply an endpoint or credentials.
type openCodeAPI struct{endpoint,password,directory string;client *http.Client}
func newOpenCodeAPI(endpoint,password,directory string)*openCodeAPI{
    return &openCodeAPI{endpoint,password,directory,&http.Client{Transport:&http.Transport{Proxy:nil,DisableKeepAlives:true,DialContext:(&net.Dialer{Timeout:5*time.Second}).DialContext,MaxResponseHeaderBytes:16384},CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}}
}
func(a *openCodeAPI)call(ctx context.Context,method,path string,input,output any)error{
    var body io.Reader;if input!=nil{raw,err:=json.Marshal(input);if err!=nil{return ErrPiTurnProtocol};body=bytes.NewReader(raw)}
    target:=a.endpoint+path+"?"+url.Values{"directory":[]string{a.directory}}.Encode()
    request,err:=http.NewRequestWithContext(ctx,method,target,body);if err!=nil{return ErrPiTurnProtocol};request.SetBasicAuth("agenux",a.password);request.Header.Set("Content-Type","application/json")
    response,err:=a.client.Do(request);if err!=nil{return ErrPiTurnTransport};defer response.Body.Close();if response.StatusCode<200||response.StatusCode>=300{return ErrPiTurnProvider}
    raw,err:=io.ReadAll(io.LimitReader(response.Body,33554433));if err!=nil||len(raw)>33554432{return ErrPiTurnProtocol}
    if output!=nil&&json.Unmarshal(raw,output)!=nil{return ErrPiTurnProtocol};return nil
}
func(a *openCodeAPI)bound(ctx context.Context,id string)error{
    if !validOpenCodeID(id){return adapter.ErrBinding};var session struct{ID,Directory string}
    if err:=a.call(ctx,"GET","/session/"+id,nil,&session);err!=nil{return err};if session.ID!=id||session.Directory!=a.directory{return adapter.ErrBinding};return nil
}
type openCodeMessage struct{
    Info struct{ID,SessionID,Role,Finish string;Time struct{Completed int64};Error json.RawMessage;Tokens struct{Input,Output,Reasoning float64;Cache struct{Read,Write float64}};Cost float64}
    Parts []struct{ID,SessionID,MessageID,Type,Text string}
}
func(m openCodeMessage)text(id string)(string,error){
    if m.Info.SessionID!=id||m.Info.ID==""||(m.Info.Role!="user"&&m.Info.Role!="assistant"){return "",ErrPiTurnProtocol}
    parts:=[]string{};for _,p:=range m.Parts{if p.SessionID!=id||p.MessageID!=m.Info.ID{return "",ErrPiTurnProtocol};if p.Type=="text"{parts=append(parts,p.Text)}};return strings.Join(parts,"\n"),nil
}
func(a *openCodeAPI)turn(ctx context.Context,id string,r PiTurnRequest)(PiTurnResult,error){
    empty:=PiTurnResult{};if !validPiTurn(&r){return empty,ErrPiTurnProtocol};if err:=a.bound(ctx,id);err!=nil{return empty,err}
    parts:=[]map[string]string{{"type":"text","text":r.Text}};for _,image:=range r.Images{parts=append(parts,map[string]string{"type":"file","mime":image.MIME,"url":"data:"+image.MIME+";base64,"+image.Data})}
    payload:=map[string]any{"parts":parts};if r.Model!=nil{payload["model"]=map[string]string{"providerID":r.Model.Provider,"modelID":r.Model.ID}}
    var message openCodeMessage
    err:=a.call(ctx,"POST","/session/"+id+"/message",payload,&message)
    if ctx.Err()!=nil{abortCtx,cancel:=context.WithTimeout(context.Background(),2*time.Second);defer cancel();var aborted bool;a.call(abortCtx,"POST","/session/"+id+"/abort",nil,&aborted);return empty,ctx.Err()}
    if err!=nil{return empty,err};if message.Info.Role!="assistant"{return empty,ErrPiTurnProtocol};if len(message.Info.Error)>0&&string(message.Info.Error)!="null"{return empty,ErrPiTurnProvider}
    if message.Info.Time.Completed<=0||message.Info.Finish==""{return empty,ErrPiTurnIncomplete}
    text,err:=message.text(id);if err!=nil{return empty,err};usage,_:=json.Marshal(map[string]any{"input":message.Info.Tokens.Input,"output":message.Info.Tokens.Output,"reasoning":message.Info.Tokens.Reasoning,"cacheRead":message.Info.Tokens.Cache.Read,"cacheWrite":message.Info.Tokens.Cache.Write,"cost":message.Info.Cost})
    return PiTurnResult{Text:text,Usage:usage},nil
}
func(a *openCodeAPI)history(ctx context.Context,id string,before *int)(adapter.HistoryPage,error){
    empty:=adapter.HistoryPage{Messages:[]adapter.HistoryMessage{}};if err:=a.bound(ctx,id);err!=nil{return empty,err}
    var rows []openCodeMessage;if err:=a.call(ctx,"GET","/session/"+id+"/message",nil,&rows);err!=nil{return empty,err};if rows==nil||len(rows)>100000{return empty,adapter.ErrHistory}
    messages:=[]adapter.HistoryMessage{};seen:=map[string]bool{};for _,row:=range rows{text,err:=row.text(id);if err!=nil||seen[row.Info.ID]{return empty,adapter.ErrHistory};seen[row.Info.ID]=true;if text!=""{messages=append(messages,adapter.HistoryMessage{ID:row.Info.ID,Role:row.Info.Role,Text:text})}}
    // OpenCode message IDs are time-sortable; native API returns chronological
    // order. Reject reordering rather than silently changing cursor semantics.
    for i:=1;i<len(messages);i++{if messages[i-1].ID>=messages[i].ID{return empty,adapter.ErrHistory}}
    end:=len(messages);if before!=nil{end=*before};if end<0||end>len(messages){return empty,adapter.ErrHistory};start,size:=end,0
    for start>0&&end-start<40{raw,_:=json.Marshal(messages[start-1]);if size+len(raw)>3000000{if start==end{return empty,adapter.ErrHistory};break};size+=len(raw);start--}
    page:=adapter.HistoryPage{Messages:messages[start:end]};if start>0{page.Next=&start};return page,nil
}
func(a *openCodeAPI)catalog(ctx context.Context)(any,error){
    var providers struct{All []struct{ID string;Models map[string]struct{ID,Name string}};Connected []string}
    if err:=a.call(ctx,"GET","/provider",nil,&providers);err!=nil{return nil,err};if providers.All==nil||providers.Connected==nil{return nil,ErrPiTurnProtocol}
    connected:=map[string]bool{};for _,id:=range providers.Connected{connected[id]=true};models:=[]map[string]string{}
    for _,p:=range providers.All{if !connected[p.ID]{continue};for id,m:=range p.Models{if m.ID!=""&&m.ID!=id{return nil,ErrPiTurnProtocol};if p.ID==""||id==""||len(p.ID)+len(id)+len(m.Name)>1024||len(models)>=2000{return nil,ErrPiTurnProtocol};models=append(models,map[string]string{"provider":p.ID,"id":id,"name":m.Name})}}
    sort.Slice(models,func(i,j int)bool{if models[i]["provider"]==models[j]["provider"]{return models[i]["id"]<models[j]["id"]};return models[i]["provider"]<models[j]["provider"]})
    var agents []struct{Name,Description,Mode string;Hidden bool};if err:=a.call(ctx,"GET","/agent",nil,&agents);err!=nil{return nil,err};if agents==nil||len(agents)>1024{return nil,ErrPiTurnProtocol}
    safe:=[]map[string]string{};for _,agent:=range agents{if agent.Hidden{continue};if agent.Name==""||len(agent.Name)+len(agent.Description)>8192{return nil,ErrPiTurnProtocol};safe=append(safe,map[string]string{"name":agent.Name,"description":agent.Description,"mode":agent.Mode})}
    metadata:=func(path string)([]map[string]string,error){var rows []struct{Name,Description string};if err:=a.call(ctx,"GET",path,nil,&rows);err!=nil{return nil,err};if rows==nil||len(rows)>1024{return nil,ErrPiTurnProtocol};result:=[]map[string]string{};for _,row:=range rows{if row.Name==""||len(row.Name)+len(row.Description)>8192{return nil,ErrPiTurnProtocol};result=append(result,map[string]string{"name":row.Name,"description":row.Description})};return result,nil}
    skills,err:=metadata("/skill");if err!=nil{return nil,err};commands,err:=metadata("/command");if err!=nil{return nil,err}
    result:=map[string]any{"models":models,"agents":safe,"skills":skills,"commands":commands};raw,err:=json.Marshal(result);if err!=nil||len(raw)>524288{return nil,ErrPiTurnProtocol};return result,nil
}
