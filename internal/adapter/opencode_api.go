//go:build darwin || linux

package adapter

import (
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
type OpenCodeAPI struct{endpoint,password,directory string;client *http.Client}
func NewOpenCodeAPI(endpoint,password,directory string)*OpenCodeAPI{
    return &OpenCodeAPI{endpoint,password,directory,&http.Client{Transport:&http.Transport{Proxy:nil,DisableKeepAlives:true,DialContext:(&net.Dialer{Timeout:5*time.Second}).DialContext,MaxResponseHeaderBytes:16384},CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}}
}
func(a *OpenCodeAPI)call(ctx context.Context,method,path string,input,output any)error{
    var body io.Reader;if input!=nil{raw,err:=json.Marshal(input);if err!=nil{return ErrTurnProtocol};body=bytes.NewReader(raw)}
    target:=a.endpoint+path+"?"+url.Values{"directory":[]string{a.directory}}.Encode()
    request,err:=http.NewRequestWithContext(ctx,method,target,body);if err!=nil{return ErrTurnProtocol};request.SetBasicAuth("agenux",a.password);request.Header.Set("Content-Type","application/json")
    response,err:=a.client.Do(request);if err!=nil{return ErrTurnTransport};defer response.Body.Close();if response.StatusCode<200||response.StatusCode>=300{return ErrTurnProvider}
    raw,err:=io.ReadAll(io.LimitReader(response.Body,33554433));if err!=nil||len(raw)>33554432{return ErrTurnProtocol}
    if output!=nil&&json.Unmarshal(raw,output)!=nil{return ErrTurnProtocol};return nil
}
func(a *OpenCodeAPI)bound(ctx context.Context,id string)error{
    if !nativeID.MatchString(id){return ErrBinding};var session struct{ID,Directory string}
    if err:=a.call(ctx,"GET","/session/"+id,nil,&session);err!=nil{return err};if session.ID!=id||session.Directory!=a.directory{return ErrBinding};return nil
}
type openCodeMessage struct{
    Info struct{ID,SessionID,Role,Finish string;Time struct{Completed int64};Error json.RawMessage;Tokens struct{Input,Output,Reasoning float64;Cache struct{Read,Write float64}};Cost float64}
    Parts []struct{ID,SessionID,MessageID,Type,Text string}
}
func(m openCodeMessage)text(id string)(string,error){
    if m.Info.SessionID!=id||m.Info.ID==""||(m.Info.Role!="user"&&m.Info.Role!="assistant"){return "",ErrTurnProtocol}
    parts:=[]string{};for _,p:=range m.Parts{if p.SessionID!=id||p.MessageID!=m.Info.ID{return "",ErrTurnProtocol};if p.Type=="text"{parts=append(parts,p.Text)}};return strings.Join(parts,"\n"),nil
}
func(a *OpenCodeAPI)Turn(ctx context.Context,id string,r TurnRequest)(TurnResult,error){
    empty:=TurnResult{};if !validTurn(&r){return empty,ErrTurnProtocol};if err:=a.bound(ctx,id);err!=nil{return empty,err}
    parts:=[]map[string]string{{"type":"text","text":r.Text}};for _,image:=range r.Images{parts=append(parts,map[string]string{"type":"file","mime":image.MIME,"url":"data:"+image.MIME+";base64,"+image.Data})}
    payload:=map[string]any{"parts":parts};if r.Model!=nil{payload["model"]=map[string]string{"providerID":r.Model.Provider,"modelID":r.Model.ID}}
    var message openCodeMessage
    err:=a.call(ctx,"POST","/session/"+id+"/message",payload,&message)
    if ctx.Err()!=nil{abortCtx,cancel:=context.WithTimeout(context.Background(),2*time.Second);defer cancel();var aborted bool;a.call(abortCtx,"POST","/session/"+id+"/abort",nil,&aborted);return empty,ctx.Err()}
    if err!=nil{return empty,err};if message.Info.Role!="assistant"{return empty,ErrTurnProtocol};if len(message.Info.Error)>0&&string(message.Info.Error)!="null"{return empty,ErrTurnProvider}
    if message.Info.Time.Completed<=0||message.Info.Finish==""{return empty,ErrTurnIncomplete}
    text,err:=message.text(id);if err!=nil{return empty,err};usage,_:=json.Marshal(map[string]any{"input":message.Info.Tokens.Input,"output":message.Info.Tokens.Output,"reasoning":message.Info.Tokens.Reasoning,"cacheRead":message.Info.Tokens.Cache.Read,"cacheWrite":message.Info.Tokens.Cache.Write,"cost":message.Info.Cost})
    return TurnResult{Text:text,Usage:usage},nil
}
func(a *OpenCodeAPI)History(ctx context.Context,id string,before *int)(HistoryPage,error){
    empty:=HistoryPage{Messages:[]HistoryMessage{}};if err:=a.bound(ctx,id);err!=nil{return empty,err}
    var rows []openCodeMessage;if err:=a.call(ctx,"GET","/session/"+id+"/message",nil,&rows);err!=nil{return empty,err};if rows==nil||len(rows)>100000{return empty,ErrHistory}
    messages:=[]HistoryMessage{};seen:=map[string]bool{};for _,row:=range rows{text,err:=row.text(id);if err!=nil||seen[row.Info.ID]{return empty,ErrHistory};seen[row.Info.ID]=true;if text!=""{messages=append(messages,HistoryMessage{ID:row.Info.ID,Role:row.Info.Role,Text:text})}}
    // OpenCode message IDs are time-sortable; native API returns chronological
    // order. Reject reordering rather than silently changing cursor semantics.
    for i:=1;i<len(messages);i++{if messages[i-1].ID>=messages[i].ID{return empty,ErrHistory}}
    end:=len(messages);if before!=nil{end=*before};if end<0||end>len(messages){return empty,ErrHistory};start,size:=end,0
    for start>0&&end-start<40{raw,_:=json.Marshal(messages[start-1]);if size+len(raw)>3000000{if start==end{return empty,ErrHistory};break};size+=len(raw);start--}
    page:=HistoryPage{Messages:messages[start:end]};if start>0{page.Next=&start};return page,nil
}
func(a *OpenCodeAPI)Catalog(ctx context.Context)(any,error){
    var providers struct{All []struct{ID string;Models map[string]struct{ID,Name string}};Connected []string}
    if err:=a.call(ctx,"GET","/provider",nil,&providers);err!=nil{return nil,err};if providers.All==nil||providers.Connected==nil{return nil,ErrTurnProtocol}
    connected:=map[string]bool{};for _,id:=range providers.Connected{connected[id]=true};models:=[]map[string]string{}
    for _,p:=range providers.All{if !connected[p.ID]{continue};for id,m:=range p.Models{if m.ID!=""&&m.ID!=id{return nil,ErrTurnProtocol};if p.ID==""||id==""||len(p.ID)+len(id)+len(m.Name)>1024||len(models)>=2000{return nil,ErrTurnProtocol};models=append(models,map[string]string{"provider":p.ID,"id":id,"name":m.Name})}}
    sort.Slice(models,func(i,j int)bool{if models[i]["provider"]==models[j]["provider"]{return models[i]["id"]<models[j]["id"]};return models[i]["provider"]<models[j]["provider"]})
    var agents []struct{Name,Description,Mode string;Hidden bool};if err:=a.call(ctx,"GET","/agent",nil,&agents);err!=nil{return nil,err};if agents==nil||len(agents)>1024{return nil,ErrTurnProtocol}
    safe:=[]map[string]string{};for _,agent:=range agents{if agent.Hidden{continue};if agent.Name==""||len(agent.Name)+len(agent.Description)>8192{return nil,ErrTurnProtocol};safe=append(safe,map[string]string{"name":agent.Name,"description":agent.Description,"mode":agent.Mode})}
    metadata:=func(path string)([]map[string]string,error){var rows []struct{Name,Description string};if err:=a.call(ctx,"GET",path,nil,&rows);err!=nil{return nil,err};if rows==nil||len(rows)>1024{return nil,ErrTurnProtocol};result:=[]map[string]string{};for _,row:=range rows{if row.Name==""||len(row.Name)+len(row.Description)>8192{return nil,ErrTurnProtocol};result=append(result,map[string]string{"name":row.Name,"description":row.Description})};return result,nil}
    skills,err:=metadata("/skill");if err!=nil{return nil,err};commands,err:=metadata("/command");if err!=nil{return nil,err}
    result:=map[string]any{"models":models,"agents":safe,"skills":skills,"commands":commands};raw,err:=json.Marshal(result);if err!=nil||len(raw)>524288{return nil,ErrTurnProtocol};return result,nil
}

type SessionRequest struct{Method string;Turn *TurnRequest;Before *int}

func(r *SessionRequest)Valid()bool{
    if r==nil{return false};switch r.Method{case "send":if r.Before!=nil||!validTurn(r.Turn){return false};var tools []json.RawMessage;return json.Unmarshal([]byte(r.Turn.Catalog),&tools)==nil&&len(tools)==0;case "history":return r.Turn==nil&&(r.Before==nil||*r.Before>=0);case "catalog":return r.Turn==nil&&r.Before==nil};return false
}

func(r *SessionRequest)Invoke(ctx context.Context,address,password string,plan Plan)(any,error){
    if !r.Valid(){return nil,ErrTurnProtocol}
    api:=NewOpenCodeAPI(address,password,plan.Directory)
    switch r.Method{
    case "send":return api.Turn(ctx,plan.NativeID,*r.Turn)
    case "history":return api.History(ctx,plan.NativeID,r.Before)
    case "catalog":return api.Catalog(ctx)
    }
    return nil,ErrTurnProtocol
}
