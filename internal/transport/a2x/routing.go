package a2x

import (
    "bytes"
    "context"
    "encoding/json"
    "net"
    "regexp"
    "strings"
    "time"
)

type Route uint8
const(
    Standard Route=iota
    BindNative
    Recover
    Exclusive
    Edit
    Turn
    Tasks
    Terminal
)

func(r Request)Route()Route{
    switch r.Method{
    case "delegated.call":
        var method string
        if json.Unmarshal(r.Params["method"],&method)==nil&&method=="agent.bind"{return BindNative}
        return Tasks
    case "session.recover":return Recover
    case "session.open":
        if raw:=r.Params["exclusive"];len(raw)>0&&string(raw)!="false"{return Exclusive}
    case "session.rename","session.archive","session.delete":return Edit
    case "message/send","task.send":return Turn
    case "session.stop":return Terminal
    default:
        if strings.HasPrefix(r.Method,"terminal."){return Terminal}
        if strings.HasPrefix(r.Method,"grant.")||strings.HasPrefix(r.Method,"tasks."){return Tasks}
    }
    return Standard
}

// The transport owns deadlines and disconnection. The authority callback
// performs live access checks even if no requests arrive.
func Run(ctx,authority context.Context,peer *net.UnixConn,interval time.Duration,check func()error,control *Control,send func(any)error,dispatch func(Request)(any,string))error{
    done:=make(chan struct{});watchDone:=make(chan struct{})
    defer func(){close(done);<-watchDone}()
    go func(){
        defer close(watchDone)
        ticker:=time.NewTicker(interval);defer ticker.Stop()
        for{select{
        case <-done:return
        case <-ctx.Done():control.Close();peer.Close();return
        case <-authority.Done():peer.Close();return
        case <-ticker.C:if check()!=nil{peer.Close();return}
        }}
    }()
    deadline:=time.Now().Add(30*time.Second)
    if err:=peer.SetReadDeadline(deadline);err!=nil{return err}
    return Serve(authority,peer,deadline,control,send,dispatch)
}

var toolName=regexp.MustCompile(`^[a-zA-Z][\w-]{0,63}$`)
func ValidInitialize(p map[string]json.RawMessage)bool{
    var version float64;if json.Unmarshal(p["version"],&version)!=nil||version!=1{return false}
    var tools []struct{Name string `json:"name"`;Description *string `json:"description"`;InputSchema struct{Type string `json:"type"`} `json:"inputSchema"`}
    raw:=p["tools"];if len(raw)==0||bytes.Equal(raw,[]byte("null"))||json.Unmarshal(raw,&tools)!=nil||len(tools)>64{return false}
    seen:=map[string]bool{}
    for _,tool:=range tools{if !toolName.MatchString(tool.Name)||tool.Name=="read_release_log"||seen[tool.Name]||tool.Description==nil||tool.InputSchema.Type!="object"{return false};seen[tool.Name]=true}
    return true
}
