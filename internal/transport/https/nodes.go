package consumerhttp

import (
    security "agenux-cli/consumersecurity"
    "bytes"
    "context"
    "encoding/base64"
    "encoding/json"
    "errors"
    "io"
    "net"
    "net/http"
    "net/netip"
    "net/url"
    "strconv"
    "strings"
    "syscall"
    "time"
)

const nodeIntrospection="/nodes/v1/oauth/introspect"

func nodeToken(value string)bool{
    if len(value)!=43{return false}
    raw,err:=base64.RawURLEncoding.Strict().DecodeString(value)
    return err==nil&&len(raw)==32
}

var sharedNetwork=netip.MustParsePrefix("100.64.0.0/10")

func privateAddress(ip netip.Addr)bool{
    ip=ip.Unmap()
    return ip.IsPrivate()||ip.IsLoopback()||sharedNetwork.Contains(ip)
}

func httpsOrigin(value string)bool{
    u,err:=url.Parse(value)
    if err!=nil||!security.HTTPS(value)||value!="https://"+u.Host||strings.HasSuffix(u.Host,":")||strings.Contains(u.Host,"%"){return false}
    if u.Port()!=""{
        port,err:=strconv.ParseUint(u.Port(),10,16)
        if err!=nil||port==0{return false}
    }
    return true
}

func PrivateConsoleOrigin(value string)bool{
    if !httpsOrigin(value){return false}
    u,_:=url.Parse(value)
    ip,err:=netip.ParseAddr(u.Hostname())
    return err!=nil||privateAddress(ip)
}

// Check each resolved address at connect time. Keep the original hostname
// for TLS verification and never send node credentials via an HTTP proxy.
func privateDialer()*net.Dialer{
    return &net.Dialer{Control:func(_,address string,_ syscall.RawConn)error{
        addr,err:=netip.ParseAddrPort(address)
        if err!=nil||!privateAddress(addr.Addr()){return errors.New("Console requires a private network address")}
        return nil
    }}
}

type nodeBinding struct{
    NodeID string `json:"node_id"`
    Origin,Issuer,Audience,Secret string
    ConsoleTenants []string `json:"console_tenants"`
}

func BindNode(origin,code string)(string,Config,error){
    transport:=&http.Transport{DialContext:privateDialer().DialContext}
    defer transport.CloseIdleConnections()
    return bindNode(origin,code,transport)
}

func bindNode(origin,code string,transport http.RoundTripper)(string,Config,error){
    if !PrivateConsoleOrigin(origin)||!nodeToken(code){return "",Config{},errors.New("invalid private Console origin or one-time code")}
    client:=http.Client{Transport:transport,Timeout:10*time.Second,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
    data,_:=json.Marshal(map[string]string{"code":code})
    resp,err:=client.Post(origin+"/nodes/v1/bind","application/json",bytes.NewReader(data))
    if err!=nil{return "",Config{},errors.New("cannot reach trusted private HTTPS Console")}
    defer resp.Body.Close()
    if resp.StatusCode==401{return "",Config{},errors.New("one-time code invalid, expired or already used")}
    var b nodeBinding
    raw,err:=io.ReadAll(io.LimitReader(resp.Body,65537))
    if err!=nil||resp.StatusCode!=200||len(raw)>65536||json.Unmarshal(raw,&b)!=nil||
        !nodeToken(b.NodeID)||!nodeToken(b.Secret)||!httpsOrigin(b.Origin)||!httpsOrigin(b.Issuer)||
        b.Audience==""||strings.ContainsAny(b.Audience,":\r\n")||b.ConsoleTenants==nil{
        return "",Config{},errors.New("invalid Console binding response")
    }
    for _,tenant:=range b.ConsoleTenants{
        if strings.TrimSpace(tenant)==""{return "",Config{},errors.New("invalid Console tenant")}
    }
    return b.Origin,Config{NodeID:b.NodeID,Issuer:b.Issuer,Audience:b.Audience,Secret:b.Secret,
        ConsoleTenants:b.ConsoleTenants,AuthorizationEvents:true,IntrospectionURL:origin+nodeIntrospection},nil
}

type statusReader func(context.Context,statusQuery)[]agentReport

func(v *verifier)startReports(read statusReader,interval time.Duration)func(){
    ctx,cancel:=context.WithCancel(context.Background())
    done:=make(chan struct{})
    go func(){
        defer close(done)
        ticker:=time.NewTicker(interval)
        defer ticker.Stop()
        q:=statusQuery{Refs:[]string{}}
        for ctx.Err()==nil{
            collect,finish:=context.WithTimeout(ctx,2*time.Second)
            agents:=read(collect,q)
            finish()
            next,err:=v.report(ctx,agents)
            if errors.Is(err,errNodeRevoked){return}
            if err==nil{q=next}
            select{case <-ctx.Done():return;case <-ticker.C:}
        }
    }()
    return func(){cancel();<-done}
}

var errNodeRevoked=errors.New("Console rejected node credentials")

func(v *verifier)report(ctx context.Context,agents []agentReport)(statusQuery,error){
    var q statusQuery
    data,err:=json.Marshal(map[string]any{"Issuer":v.cfg.Issuer,"Audience":v.cfg.Audience,"Agents":agents,"NodeID":v.cfg.NodeID})
    if err!=nil{return q,err}
    endpoint:=strings.TrimSuffix(v.endpoint,nodeIntrospection)+"/nodes/v1/report"
    req,err:=http.NewRequestWithContext(ctx,"POST",endpoint,bytes.NewReader(data))
    if err!=nil{return q,err}
    req.Header.Set("Content-Type","application/json")
    req.SetBasicAuth(v.cfg.Audience,v.cfg.Secret)
    resp,err:=v.client.Do(req)
    if err!=nil{return q,err}
    defer resp.Body.Close()
    if resp.StatusCode==401{return q,errNodeRevoked}
    raw,err:=io.ReadAll(io.LimitReader(resp.Body,16385))
    if err!=nil||resp.StatusCode!=200||len(raw)>16384||json.Unmarshal(raw,&q)!=nil||q.Refs==nil||!q.valid(){
        return statusQuery{},errors.New("invalid Console report response")
    }
    return q,nil
}
