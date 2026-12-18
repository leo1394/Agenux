package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "bytes"
    "context"
    "encoding/json"
    "io/fs"
    "slices"
    "strings"
)

type ToolIntent struct{
    Version int `json:"version"`
    Decision string `json:"decision"`
    Message string `json:"message_id"`
    Call string `json:"call_id"`
}

type turnIntent struct{
    message,current string
    prior []string
    guard struct{OK,Busy,Protected bool;Binding string;Selected []string}
    controls []struct{Target,Action,Label string;Enabled,NeedsConfirmation *bool;IntentEligible bool;Options []string}
    paths map[string]string
    used map[string]bool
}

func(a ToolAccess)intentPartition()string{
    if a.Client==""||a.Grant==""||a.Thumb==""{return ""}
    return textDigest(a.Client,a.Grant,a.Thumb)
}

func newTurnIntent(turn session.TextTurn,history []session.TextTurn)*turnIntent{
    v:=&turnIntent{message:turn.ID,current:turn.Input,used:map[string]bool{},paths:map[string]string{}}
    if turn.IntentPartition==""{return v}
    for n:=len(history)-1;n>=0&&len(v.prior)<3;n--{
        old:=history[n]
        if old.IntentPartition!=turn.IntentPartition||old.Submitted>turn.Submitted||old.Submitted<turn.Submitted-600||
            old.Status!="done"||len(old.Input)>4096||strings.TrimSpace(old.Input)==""{break}
        v.prior=append(v.prior,old.Input)
    }
    slices.Reverse(v.prior)
    return v
}

// Only retain identity/state facts for comparing a future operation. These
// values are never sent to the reviewer and never constitute permission.
func(v *turnIntent)observe(t adapter.HostTool,args map[string]json.RawMessage,raw string){
    var reply ToolReply
    if json.Unmarshal([]byte(raw),&reply)!=nil||reply.Error{return}
    switch t.Server+"/"+t.Name{
    case "guard/guard_status","guard/guard_services":
        v.guard.OK=false
        var state struct{OK,Busy,Protected bool;Binding string;Selected []string}
        if json.Unmarshal([]byte(reply.Text),&state)==nil&&state.OK&&state.Binding!=""{
            if t.Name=="guard_status"&&state.Binding==v.guard.Binding{state.Selected=v.guard.Selected}
            v.guard=state
        }
    case "builtin/app_inspect","builtin/app_wait":
        v.controls=nil
        var state struct{Controls json.RawMessage}
        if json.Unmarshal([]byte(reply.Text),&state)==nil&&json.Unmarshal(state.Controls,&v.controls)!=nil{v.controls=nil}
    case "builtin/workspace_read":
        var state struct{SHA256 string;Truncated bool}
        var path string
        if json.Unmarshal(args["path"],&path)==nil{
            delete(v.paths,path)
            if json.Unmarshal([]byte(reply.Text),&state)==nil&&!state.Truncated&&len(state.SHA256)==64{v.paths[path]=state.SHA256}
        }
    case "guard/guard_enable_protection","guard/guard_start","builtin/app_execute":
        v.guard.OK=false
        v.controls=nil
    }
}

func intentArgs(raw json.RawMessage)map[string]json.RawMessage{
    d:=json.NewDecoder(bytes.NewReader(raw))
    token,err:=d.Token()
    if err!=nil||token!=json.Delim('{'){return nil}
    fields:=map[string]json.RawMessage{}
    for d.More(){
        key,err:=d.Token()
        name,ok:=key.(string)
        if err!=nil||!ok||fields[name]!=nil{return nil}
        var value json.RawMessage
        if d.Decode(&value)!=nil||string(value)=="null"{return nil}
        fields[name]=value
    }
    return fields
}

// Native controls may separate the item and field with a middle dot.
// Compare the complete label, never a substring of a host target.
func controlLabel(s string)string{
    return strings.Join(strings.Fields(strings.ReplaceAll(s," · "," ")),"")
}

func(v *turnIntent)matches(t adapter.HostTool,raw json.RawMessage,f adapter.IntentFinding)bool{
    args:=intentArgs(raw)
    field:=func(k string)string{var s string;json.Unmarshal(args[k],&s);return s}
    targets:=f.Targets
    if len(targets)==0{return false}
    switch t.Server+"/"+t.Name{
    case "guard/guard_enable_protection","guard/guard_start":
        if !v.guard.OK||v.guard.Busy||v.guard.Binding!=field("binding")||!identity.ValidPrincipalID(strings.ToLower(field("requestId"))){return false}
        if t.Name=="guard_enable_protection"{return len(args)==2&&slices.Equal(targets,[]string{"protection"})}
        var services []string
        if len(args)!=3||!v.guard.Protected||json.Unmarshal(args["services"],&services)!=nil||len(services)==0||len(services)>256||len(services)!=len(v.guard.Selected){return false}
        for i,s:=range services{
            if s==""||slices.Index(services,s)!=i||!slices.Contains(v.guard.Selected,s){return false}
        }
        if slices.Equal(targets,[]string{"selected"}){return true}
        if len(targets)!=len(services){return false}
        for _,s:=range services{if !slices.Contains(targets,s){return false}}
        return true
    case "builtin/app_execute":
        action:=field("action")
        if field("target")==""||targets[0]==""{return false}
        switch action{
        case "click":
            if len(args)!=2||len(targets)!=1{return false}
        case "select":
            if len(args)!=3||len(targets)!=2||targets[1]==""||f.Kind!="direct"||controlLabel(targets[0])==""||
                !strings.Contains(controlLabel(v.current),controlLabel(targets[0]))||!strings.Contains(v.current,targets[1]){return false}
        default:return false
        }
        matched:=false
        for _,c:=range v.controls{
            labelMatches:=controlLabel(c.Label)==controlLabel(targets[0])
            if c.Target!=field("target")&&!labelMatches{continue}
            if matched||c.Target!=field("target")||!labelMatches||c.Action!=action||
                c.NeedsConfirmation==nil||c.Enabled!=nil&&!*c.Enabled{return false}
            if action=="select"{
                if c.Enabled==nil||!c.IntentEligible{return false}
                options:=0
                for _,option:=range c.Options{
                    heading,_,_:=strings.Cut(option," · ")
                    if option!=targets[1]&&heading!=targets[1]{continue}
                    if option!=field("value"){return false}
                    options++
                }
                if options!=1{return false}
            }else if *c.NeedsConfirmation{return false}
            matched=true
        }
        return matched
    case "builtin/workspace_create","builtin/workspace_apply_patch":
        path:=field("path")
        if f.Kind!="direct"||!fs.ValidPath(path)||path=="."||strings.ContainsAny(path,"\\:\x00\r\n")||strings.HasPrefix(path,".")||strings.Contains(path,"/."){return false}
        for _,part:=range targets{if part==""||!strings.Contains(v.current,part){return false}}
        if t.Name=="workspace_create"{return len(args)==2&&slices.Equal(targets,[]string{path,field("text")})}
        return len(args)==4&&v.paths[path]!=""&&v.paths[path]==field("expectedHash")&&
            slices.Equal(targets,[]string{path,field("oldText"),field("newText")})
    }
    return false
}

func(v *turnIntent)review(ctx context.Context,t adapter.HostTool,args json.RawMessage,call string,judge adapter.IntentReview)*ToolIntent{
    if v==nil||v.message==""{return nil}
    switch t.Server+"/"+t.Name{
    case "guard/guard_start","guard/guard_enable_protection","builtin/workspace_create","builtin/workspace_apply_patch","builtin/app_execute":
    default:return nil
    }
    out:=&ToolIntent{1,"ask",v.message,call}
    if judge==nil||strings.TrimSpace(v.current)==""||len(v.current)>8192{return out}
    key:=t.Name
    if t.Server=="builtin"{
        fields:=intentArgs(args)
        var target string
        if t.Name=="app_execute"{json.Unmarshal(fields["target"],&target)}else{json.Unmarshal(fields["path"],&target)}
        key=textDigest(t.Name,target)
    }
    if v.used[key]{return out}
    v.used[key]=true
    f:=judge(ctx,t.Name,v.current,v.prior)
    if ctx.Err()!=nil{return out}
    switch f.Kind{
    case "deny":out.Decision="deny"
    case "direct","continuation":
        if f.Kind=="continuation"&&len(v.prior)==0{return out}
        if v.matches(t,args,f){out.Decision="allow"}
    }
    return out
}
