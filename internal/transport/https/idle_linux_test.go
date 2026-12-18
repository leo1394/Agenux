package consumerhttp

import (
    "crypto/tls"
    "crypto/x509"
    "bufio"
    "net"
    "net/http"
    "net/http/httptest"
    "os"
    "sync"
    "testing"
    "time"

    "agenux-cli/internal/consumerstats"
)

// Local TLS only. A completed request enters HTTP keep-alive, without an
// application session or a worker. The client and server share one process.
func TestBuilderIdleTLS(t *testing.T){
    if os.Getenv("AGENUX_TEST_IDLE_TLS")!="1"{t.Skip("explicit loopback load test")}
    handler:=measuredHandler{http.NotFoundHandler()}
    server:=httptest.NewUnstartedServer(handler)
    server.Config.ConnState=handler.ConnState
    server.Config.IdleTimeout=30*time.Second
    server.StartTLS()
    defer server.Close()
    roots:=x509.NewCertPool()
    roots.AddCert(server.Certificate())
    conns:=make([]*tls.Conn,10000)
    defer func(){for _,c:=range conns{if c!=nil{c.Close()}}}()
    cfg:=&tls.Config{RootCAs:roots}
    startCount:=consumerstats.Connections.Load()
    start:=time.Now()
    for n:=0;n<10000;n+=50{
        var wg sync.WaitGroup
        for i:=range 50{
            wg.Add(1)
            go func(){
                defer wg.Done()
                conn,err:=tls.DialWithDialer(&net.Dialer{Timeout:5*time.Second},"tcp",server.Listener.Addr().String(),cfg)
                if err!=nil{t.Error(err);return}
                conns[n+i]=conn
                conn.SetDeadline(time.Now().Add(5*time.Second))
                req,err:=http.NewRequest("HEAD",server.URL,nil)
                if err!=nil||req.Write(conn)!=nil{t.Error("write failed");return}
                resp,err:=http.ReadResponse(bufio.NewReader(conn),req)
                if err!=nil{t.Error(err);return}
                resp.Body.Close()
                if resp.StatusCode!=404{t.Error("unexpected status")}
            }()
        }
        wg.Wait()
        if t.Failed(){return}
        total:=n+50
        if total==1000||total==5000||total==10000{
            time.Sleep(250*time.Millisecond)
            got:=consumerstats.Connections.Load()-startCount
            t.Log("connections",got,"elapsed",time.Since(start))
            if got!=int64(total){t.Fatal("connection count mismatch",total)}
        }
    }
}
