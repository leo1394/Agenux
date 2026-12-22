package main

import (
    security "agenux-cli/consumersecurity"
    consumerhttp "agenux-cli/internal/transport/https"
    "bufio"
    "bytes"
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "os/signal"
    "strings"
    "syscall"

    "golang.org/x/term"
)

func bindingCode(in,out *os.File,stdin bool)(string,error){
    if stdin{
        if term.IsTerminal(int(in.Fd())){return "",errors.New("omit --code-stdin for hidden terminal input")}
        raw,err:=io.ReadAll(io.LimitReader(in,46))
        if err!=nil||len(raw)>45{return "",errors.New("expected one access code on stdin")}
        return strings.TrimSuffix(strings.TrimSuffix(string(raw),"\n"),"\r"),nil
    }
    if privateMFATerminal(in,out)!=nil{return "",errors.New("use a private terminal or pipe the code with --code-stdin")}
    ctx,cancel:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM,syscall.SIGHUP)
    defer cancel()
    state,err:=privateTermios(in.Fd());if err!=nil{return "",err}
    quiet:=state;quiet.Lflag &^= syscall.ECHO|syscall.ECHONL
    if err=setPrivateTermios(in.Fd(),&quiet);err!=nil{return "",err}
    defer fmt.Fprintln(out)
    defer setPrivateTermios(in.Fd(),&state)
    if _,err=fmt.Fprint(out,"One-time access code: ");err!=nil{return "",err}
    return readPrivateMFALine(ctx,bufio.NewReaderSize(in,128))
}

type gatewaySettings struct{
    security.Service
    consumerhttp.Config
}

func gatewayBefore(path string,replace bool)(gatewaySettings,[]byte,error){
    var g gatewaySettings
    st,err:=os.Lstat(path)
    if os.IsNotExist(err){return g,nil,nil}
    if err!=nil{return g,nil,err}
    if !st.Mode().IsRegular()||int(st.Sys().(*syscall.Stat_t).Uid)!=os.Geteuid()||st.Sys().(*syscall.Stat_t).Nlink!=1||
        st.Mode().Perm()&0077!=0||st.Size()>1<<20{return g,nil,errors.New("expected a private gateway.json owned by this account")}
    raw,err:=os.ReadFile(path);if err!=nil{return g,nil,err}
    dec:=json.NewDecoder(bytes.NewReader(raw));dec.DisallowUnknownFields()
    if !json.Valid(raw)||dec.Decode(&g)!=nil||g.Origin==""||g.Route!=nil||g.Applications!=nil{
        return g,nil,errors.New("expected a Router gateway.json")
    }
    if !replace{
        var fields map[string]json.RawMessage
        json.Unmarshal(raw,&fields)
        template:=g.Secret==""&&(g.Origin=="https://ai.example.org"||g.Origin=="https://ai.example.com")&&
            (g.IntrospectionSocket==""||g.IntrospectionSocket=="/run/agenux-console/introspect.sock")
        for key:=range fields{
            switch key{case "Origin","Listen","Secret","IntrospectionSocket":default:template=false}
        }
        if !template&&(g.Secret!=""||g.NodeID!=""||g.IntrospectionURL!=""||g.IntrospectionSocket!=""||g.Audience!=""||g.Issuer!=""||g.ConsoleTenants!=nil){return g,nil,errors.New("existing gateway.json requires --replace to rebind")}
    }
    return g,raw,nil
}

type nodeExchange func(string,string)(string,consumerhttp.Config,error)
