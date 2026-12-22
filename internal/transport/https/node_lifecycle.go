package consumerhttp

import (
    "bytes"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net/http"
    "strings"
    "time"
)

type NodeState struct{
    NodeID string `json:"node_id"`
    Origin string `json:"origin"`
    Issuer string `json:"issuer"`
    Audience string `json:"audience"`
    ConsoleTenants []string `json:"console_tenants"`
    Name string `json:"name"`
    Online bool `json:"online"`
    Ready int `json:"ready"`
    Slots int `json:"slots"`
    Tasks int `json:"tasks"`
    Pending bool `json:"pending"`
    Seen int64 `json:"seen_ms"`
    Server int64 `json:"server_ms"`
}

var ErrNodeUnauthorized=errors.New("Console rejected node credentials (401)")
var ErrNodeConflict=errors.New("Console node operation conflict (409)")
var ErrNodeUncertain=errors.New("cannot confirm operation with private HTTPS Console")

func NodeOrigin(c Config)string{
    origin,ok:=strings.CutSuffix(c.IntrospectionURL,nodeIntrospection)
    if !ok||!PrivateConsoleOrigin(origin)||c.IntrospectionSocket!=""{return ""}
    return origin
}

func NodeAction(c Config,action,candidate string)(NodeState,error){
    tr:=&http.Transport{DialContext:privateDialer().DialContext}
    defer tr.CloseIdleConnections()
    return nodeAction(c,action,candidate,tr)
}

func nodeAction(c Config,action,candidate string,tr http.RoundTripper)(NodeState,error){
    var s NodeState
    origin:=NodeOrigin(c)
    if origin==""||!nodeToken(c.NodeID)||!nodeToken(c.Secret)||c.Audience==""||strings.ContainsAny(c.Audience,":\r\n"){
        return s,errors.New("invalid node binding")
    }
    fields:=map[string]string{"node_id":c.NodeID}
    switch action{
    case "refresh","cancel":
        if !nodeToken(candidate)||candidate==c.Secret{return s,errors.New("invalid candidate credential")}
        fields["secret"]=candidate
    case "status","commit","unbind":
        if candidate!=""{return s,errors.New("unexpected candidate")}
    default:return s,errors.New("invalid node operation")
    }
    raw,_:=json.Marshal(fields)
    req,err:=http.NewRequest("POST",origin+"/nodes/v1/"+action,bytes.NewReader(raw))
    if err!=nil{return s,errors.New("invalid Console endpoint")}
    req.Header.Set("Content-Type","application/json")
    req.SetBasicAuth(c.Audience,c.Secret)
    client:=http.Client{Timeout:5*time.Second,Transport:tr,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
    resp,err:=client.Do(req)
    if err!=nil{return s,ErrNodeUncertain}
    defer resp.Body.Close()
    switch resp.StatusCode{
    case 401:return s,ErrNodeUnauthorized
    case 409:return s,ErrNodeConflict
    case 204:
        if action!="status"&&action!="refresh"{return s,nil}
    case 200:
        if action=="status"||action=="refresh"{
            body,err:=io.ReadAll(io.LimitReader(resp.Body,65537))
            var flags struct{Pending,Online *bool}
            if err!=nil||len(body)>65536||json.Unmarshal(body,&s)!=nil||json.Unmarshal(body,&flags)!=nil||
                flags.Pending==nil||flags.Online==nil||s.NodeID!=c.NodeID||s.Audience!=c.Audience||
                !httpsOrigin(s.Origin)||!httpsOrigin(s.Issuer)||s.ConsoleTenants==nil||s.Name==""||
                s.Server<=0||s.Seen<0||s.Tasks<0||s.Ready<0||s.Slots<0||action=="refresh"&&!s.Pending{
                return NodeState{},errors.New("invalid Console node profile")
            }
            for _,tenant:=range s.ConsoleTenants{
                if strings.TrimSpace(tenant)==""{return NodeState{},errors.New("invalid Console tenant")}
            }
            return s,nil
        }
    default:
        if resp.StatusCode>=500{return s,ErrNodeUncertain}
        return s,fmt.Errorf("Console rejected %s (HTTP %d)",action,resp.StatusCode)
    }
    return s,ErrNodeUncertain
}
