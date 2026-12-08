package task

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/store"
    "encoding/base64"
    "encoding/json"
    "net/url"
    "sort"
    "strings"
)
type PushConfig struct{ID string `json:"id"`;TaskID string `json:"taskId"`;URL string `json:"url"`;Token string `json:"token,omitempty"`}
type PushRecord struct{Config PushConfig;GrantID,Generation string;Cursor uint64;Retries int;Next int64}
func validPushURL(value string)bool{
    if len(value)>2048{return false};u,err:=url.Parse(value);if err!=nil||u.Host==""||u.User!=nil||u.Fragment!=""||u.Opaque!=""{return false}
    return u.Scheme=="https"||u.Scheme=="http"&&(u.Hostname()=="127.0.0.1"||u.Hostname()=="::1")
}
func validPushConfig(c PushConfig)bool{return c.ID!=""&&len(c.ID)<=200&&identity.ValidPrincipalID(c.TaskID)&&validPushURL(c.URL)&&len(c.Token)<=4096&&!strings.ContainsAny(c.Token,"\r\n\x00")}
func validPushRecords(d document)bool{
    if len(d.Push)>1024{return false};tasks:=map[string]Task{};for _,t:=range d.Tasks{tasks[t.ID]=t};seen:=map[string]bool{}
    for _,p:=range d.Push{t:=tasks[p.Config.TaskID];key:=p.Config.TaskID+"\x00"+p.Config.ID;if !validPushConfig(p.Config)||!identity.ValidPrincipalID(p.Generation)||t.ID==""||t.GrantID!=p.GrantID||seen[key]||p.Cursor>d.NextSeq*2+1||p.Retries<0||p.Retries>8||p.Next<0{return false};seen[key]=true};return true
}
func (l *Ledger) addPush(d *document,gid string,t Task,raw json.RawMessage)(PushConfig,error){
    if len(l.endpoints)==0{return PushConfig{},ErrA2APush}
    var fields map[string]json.RawMessage;if len(raw)>8192||json.Unmarshal(raw,&fields)!=nil||fields==nil{return PushConfig{},ErrA2AInput}
    if len(fields["authentication"])>0&&string(fields["authentication"])!="null"{return PushConfig{},ErrA2AInput}
    c:=PushConfig{TaskID:t.ID};for key,target:=range map[string]*string{"id":&c.ID,"url":&c.URL,"token":&c.Token}{if value,exists:=fields[key];exists{if string(value)=="null"||json.Unmarshal(value,target)!=nil{return c,ErrA2AInput}}}
    if _,exists:=fields["id"];!exists{var err error;c.ID,err=uuid();if err!=nil{return c,err}}
    if !validPushConfig(c)||l.endpoints[c.URL]==""{return c,ErrA2AInput};if len(d.Push)>=1024{return c,ErrLimit}
    for _,row:=range d.Push{if row.Config.TaskID==c.TaskID&&row.Config.ID==c.ID{return c,ErrA2AInput}}
    generation,err:=uuid();if err!=nil{return c,err};d.Push=append(d.Push,PushRecord{Config:c,GrantID:gid,Generation:generation,Cursor:statusEvents(t)[len(statusEvents(t))-1].Seq*2+1});return c,nil
}
func (l *Ledger) pushCall(p identity.Principal,gid,credential,method string,args map[string]json.RawMessage)(any,error){
    var result any
    err:=l.state.Update(func(tx *store.Tx)error{
        d,err:=l.load(tx);if err!=nil{return err};if _,err=l.authorize(&d,p,gid,credential);err!=nil{return err};if len(l.endpoints)==0{return ErrA2APush}
        var target Task;for _,t:=range d.Tasks{if t.GrantID==gid&&t.ID==a2aString(args,"taskId"){target=t;break}};if target.ID==""{return ErrA2ANotFound}
        if method=="CreateTaskPushNotificationConfig"{raw,_:=json.Marshal(args);result,err=l.addPush(&d,gid,target,raw);if err!=nil{return err};return save(tx,d)}
        if method=="ListTaskPushNotificationConfigs"{
            size,err:=a2aInteger(args,"pageSize",50,1,100);if err!=nil{return err};scope:=digest(gid+"\x00"+target.ID)[:16];last:=""
            if token:=a2aString(args,"pageToken");token!=""{raw,err:=base64.RawURLEncoding.DecodeString(token);var parsed struct{Scope,Last string};if err!=nil||len(raw)>512||json.Unmarshal(raw,&parsed)!=nil||parsed.Scope!=scope||len(parsed.Last)>200{return ErrA2AInput};last=parsed.Last}
            rows:=[]PushConfig{};for _,row:=range d.Push{if row.GrantID==gid&&row.Config.TaskID==target.ID&&row.Config.ID>last{rows=append(rows,row.Config)}};sort.Slice(rows,func(i,j int)bool{return rows[i].ID<rows[j].ID})
            next:="";if len(rows)>size{rows=rows[:size];raw,_:=json.Marshal(map[string]string{"scope":scope,"last":rows[len(rows)-1].ID});next=base64.RawURLEncoding.EncodeToString(raw)};result=map[string]any{"configs":rows,"nextPageToken":next};return nil
        }
        for i,row:=range d.Push{if row.GrantID!=gid||row.Config.TaskID!=target.ID||row.Config.ID!=a2aString(args,"id"){continue}
            switch method{case "GetTaskPushNotificationConfig":result=row.Config;return nil
            case "DeleteTaskPushNotificationConfig":d.Push=append(d.Push[:i],d.Push[i+1:]...);result=map[string]any{};return save(tx,d)
            default:return ErrA2AMethod}
        };return ErrA2ANotFound
    });return result,err
}
