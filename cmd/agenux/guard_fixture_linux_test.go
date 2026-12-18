package main

import (
    "crypto/tls"
    "fmt"
    "log"
    "net"
    "net/http"
    "net/http/httputil"
    "net/netip"
    "net/url"
    "os"
    "strings"
    "testing"
    "time"
)

// Dedicated synthetic endpoint. Reject all peers except one tailnet
// address before the TLS handshake. No administrative or private routes.
type onePeer struct{net.Listener;peer netip.Addr}
type fixtureErrors struct{}
func(fixtureErrors)Write(p []byte)(int,error){
    line:=string(p)
    msg:="other"
    for _,name:=range []string{"bad certificate","unknown certificate","certificate unknown","unknown ca","unsupported certificate","handshake failure","internal error","EOF","timeout","reset by peer"}{
        if strings.Contains(line,name){msg=name;break}
    }
    fmt.Println("fixture",time.Now().UnixMilli(),"handshake_error",strings.Contains(line,"TLS handshake error"),"remote_alert",strings.Contains(line,"remote error:"),msg)
    return len(p),nil
}
func(l onePeer)Accept()(net.Conn,error){
    for{
        c,err:=l.Listener.Accept()
        if err!=nil{return nil,err}
        if c.RemoteAddr().(*net.TCPAddr).AddrPort().Addr()==l.peer{return c,nil}
        c.Close()
    }
}

func serveGuardFixture(t *testing.T,addr,api string){
    prefix:=netip.MustParsePrefix("100.64.0.0/10")
    source,err:=netip.ParseAddr(os.Getenv("AGENUX_TEST_GUARD_SOURCE"))
    target,e:=netip.ParseAddrPort(addr)
    if err!=nil||e!=nil||!prefix.Contains(source)||!prefix.Contains(target.Addr())||source==target.Addr()||target.Port()<1024||os.Getenv("AGENUX_TEST_LIVE_PROBE")!=""{t.Fatal("tailnet fixture only")}
    makeProxy:=func(s string)*httputil.ReverseProxy{
        a,err:=netip.ParseAddrPort(s)
        if err!=nil||!a.Addr().IsLoopback(){t.Fatal("loopback only")}
        p:=httputil.NewSingleHostReverseProxy(&url.URL{Scheme:"http",Host:s})
        p.Transport=&http.Transport{}
        p.ModifyResponse=func(r *http.Response)error{
            kind:="resource"
            for _,part:=range []string{"challenge","token","messages","claim","result","cancel","events","sessions","capabilities"}{
                if strings.HasSuffix(r.Request.URL.Path,"/"+part){kind=part;break}
            }
            fmt.Println("fixture",kind,r.StatusCode)
            return nil
        }
        return p
    }
    resource,issuer:=makeProxy(api),makeProxy(os.Getenv("AGENUX_TEST_GUARD_ISSUER"))
    http.DefaultTransport=acceptanceModel{}
    handler:=http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        if r.Host!=addr||r.URL.RawPath!=""{fmt.Println("fixture rejected 400");w.WriteHeader(400);return}
        switch r.URL.Path{
        case "/fixture-health":
            if r.Method!="GET"||r.URL.RawQuery!=""{w.WriteHeader(400);return}
            w.Header().Set("Cache-Control","no-store")
            w.WriteHeader(204)
            fmt.Println("fixture",time.Now().UnixMilli(),"health 204")
        case "/oauth/challenge","/oauth/token","/oauth/revoke":issuer.ServeHTTP(w,r)
        default:
            if !strings.HasPrefix(r.URL.Path,"/v1/"){w.WriteHeader(404);return}
            resource.ServeHTTP(w,r)
        }
    })
    l,err:=net.Listen("tcp4",addr);if err!=nil{t.Fatal(err)}
    defer l.Close()
    s:=&http.Server{Handler:handler,ReadHeaderTimeout:5*time.Second,IdleTimeout:30*time.Second,ErrorLog:log.New(fixtureErrors{},"",0),TLSConfig:&tls.Config{MinVersion:tls.VersionTLS13,NextProtos:[]string{"http/1.1"}},TLSNextProto:map[string]func(*http.Server,*tls.Conn,http.Handler){}}
    s.TLSConfig.GetConfigForClient=func(h *tls.ClientHelloInfo)(*tls.Config,error){
        fmt.Println("fixture",time.Now().UnixMilli(),"hello sni",h.ServerName!="","alpn",len(h.SupportedProtos)>0)
        return nil,nil
    }
    s.ConnState=func(c net.Conn,state http.ConnState){
        if state==http.StateIdle{return}
        cs:=c.(*tls.Conn).ConnectionState()
        fmt.Println("fixture",time.Now().UnixMilli(),state,"complete",cs.HandshakeComplete,"tls13",cs.Version==tls.VersionTLS13,"http11",cs.NegotiatedProtocol=="http/1.1")
    }
    go func(){if s.ServeTLS(onePeer{l,source},"cert.pem","key.pem")!=nil{os.Exit(2)}}()
    if err=serveConsumer("resource.json");err!=nil{t.Fatal(err)}
}
