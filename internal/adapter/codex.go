package adapter

import (
    "bufio"
    "encoding/json"
    "io"
)

// The execution broker owns the process, pipes, identity and deadline. No
// provider output (including protocol errors) is forwarded to control logs.
func ExchangeThread(in io.Writer,out io.Reader,cwd string,plan Plan,resume bool,selection *CodexSelection)(string,error){
    if selection!=nil{return StartCodexThread(in,out,cwd,plan.Session,selection)}
    if resume{return ProbeCodexResume(in,out,cwd,plan.NativeID)}
    return CodexThread(in,out,cwd,plan.Session,plan.NativeID)
}

func CodexServerArgs()[]string{return []string{"app-server","--listen","stdio://"}}
func CodexThread(in io.Writer,out io.Reader,cwd,sid,id string)(string,error){
    return codexExchange(in,out,cwd,sid,id,false,nil,false)
}
// Probe a synthetic session during upgrades. Only the temporary probe is
// resumed here. Normal launches read metadata and let the PTY own resume.
func ProbeCodexResume(in io.Writer,out io.Reader,cwd,id string)(string,error){
    if !threadUUID.MatchString(id){return "",ErrNative}
    return codexExchange(in,out,cwd,"",id,true,nil,false)
}
func StartCodexThread(in io.Writer,out io.Reader,cwd,sid string,selection *CodexSelection)(string,error){
    return codexExchange(in,out,cwd,sid,"",false,selection,false)
}
// Catalogue-only requests never create a provider thread or submit a prompt.
func CodexCatalogue(in io.Writer,out io.Reader,current string)(string,error){
    return codexExchange(in,out,"/work","","",false,&CodexSelection{Current:current},true)
}
func codexExchange(in io.Writer,out io.Reader,cwd,sid,id string,resume bool,selection *CodexSelection,catalogue bool)(string,error){
    if !absolute(cwd)||id!=""&&!threadUUID.MatchString(id){return "",ErrNative}
    enc:=json.NewEncoder(in)
    lines:=bufio.NewScanner(out);lines.Buffer(make([]byte,4096),4<<20)
    type result struct{Thread struct{ID,Cwd string};Model,ModelProvider,NextCursor string;Data []codexModel}
    call:=func(seq int,method string,params any)(result,error){
        if enc.Encode(map[string]any{"id":seq,"method":method,"params":params})!=nil{return result{},ErrNative}
        for i:=0;i<128&&lines.Scan();i++{
            var reply struct{ID *int;Method string;Error json.RawMessage;Result *result}
            if json.Unmarshal(lines.Bytes(),&reply)!=nil{return result{},ErrNative}
            if reply.ID==nil&&reply.Method!=""{continue}
            if reply.ID==nil||*reply.ID!=seq||reply.Method!=""||reply.Error!=nil||reply.Result==nil{return result{},ErrNative}
            return *reply.Result,nil
        }
        return result{},ErrNative
    }
    _,err:=call(1,"initialize",map[string]any{"clientInfo":map[string]string{"name":"agenux","title":"Agenux","version":"1.0"}})
    if err!=nil||enc.Encode(map[string]string{"method":"initialized"})!=nil{return "",ErrNative}
    if id!=""{
        method:="thread/read";params:=map[string]any{"threadId":id,"includeTurns":false}
        if resume{method="thread/resume";params=map[string]any{"threadId":id}}
        res,err:=call(2,method,params)
        if err!=nil||res.Thread.ID!=id||res.Thread.Cwd!=cwd{return "",ErrBinding}
        return id,nil
    }
    seq:=2
    params:=map[string]any{"cwd":cwd,"approvalPolicy":"on-request","sandbox":"workspace-write","ephemeral":false}
    if selection!=nil{
        // Only a complete, bounded native catalogue can advance the selection.
        chosen:=selectAstra(selection.Current,nil)
        var rows []codexModel
        query:=map[string]any{"limit":100}
        for page:=0;page<8;page++{
            result,e:=call(seq,"model/list",query);seq++
            if e!=nil||len(result.Data)>100{break}
            rows=append(rows,result.Data...)
            if result.NextCursor==""{chosen=selectAstra(chosen,rows);break}
            if len(result.NextCursor)>1024{break}
            query["cursor"]=result.NextCursor
        }
        if catalogue{return chosen,nil}
        params["model"]=chosen
    }
    res,err:=call(seq,"thread/start",params)
    if err!=nil||!threadUUID.MatchString(res.Thread.ID)||res.Thread.Cwd!=cwd{return "",ErrNative}
    if selection!=nil{
        if res.Model!=params["model"]||res.ModelProvider!="openai"{return "",ErrBinding}
        selection.Selected=res.Model
    }
    // An empty thread may otherwise disappear on shutdown. Persist metadata
    // without injecting messages or asking a model to perform a turn.
    id=res.Thread.ID
    if _,err=call(seq+1,"thread/name/set",map[string]string{"threadId":id,"name":"Agenux "+sid});err!=nil{return "",err}
    return id,nil
}
