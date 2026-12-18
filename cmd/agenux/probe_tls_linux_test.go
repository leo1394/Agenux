package main

import (
    "bufio"
    "crypto/tls"
    "fmt"
    "net"
    "net/http"
    "os"
    "testing"
    "time"
)

// Stop at a verified TLS handshake, with no model request or credentials.
func TestBuilderProbeTLS(t *testing.T){
    if os.Getenv("AGENUX_TEST_PROBE_TLS")!="1"{t.Skip("explicit connectivity check")}
    req,_:=http.NewRequest("POST","https://api.openai.com/v1/responses",nil)
    proxy,err:=http.ProxyFromEnvironment(req)
    if err!=nil||proxy==nil||proxy.Scheme!="http"||proxy.User!=nil||!net.ParseIP(proxy.Hostname()).IsLoopback(){t.Fatal("expected local proxy")}
    s,err:=net.DialTimeout("tcp",proxy.Host,5*time.Second)
    if err!=nil{t.Fatal("local proxy unavailable")}
    defer s.Close()
    s.SetDeadline(time.Now().Add(12*time.Second))
    fmt.Fprint(s,"CONNECT api.openai.com:443 HTTP/1.1\r\nHost: api.openai.com:443\r\n\r\n")
    resp,err:=http.ReadResponse(bufio.NewReader(s),&http.Request{Method:"CONNECT"})
    if err!=nil||resp.StatusCode!=200{t.Fatal("CONNECT unavailable")}
    c:=tls.Client(s,&tls.Config{ServerName:req.URL.Hostname(),MinVersion:tls.VersionTLS12,NextProtos:[]string{"h2","http/1.1"}})
    if err=c.Handshake();err!=nil{t.Fatal("TLS verification",err)}
    t.Log("trusted TLS connection",c.ConnectionState().NegotiatedProtocol)
    c.Close()
}
