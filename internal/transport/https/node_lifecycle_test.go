package consumerhttp

import (
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net/http"
    "net/http/httptest"
    "strings"
    "sync/atomic"
    "testing"
)

func TestNodeControlProtocol(t *testing.T){
    node,old,next:=nodeFixture("n"),nodeFixture("o"),nodeFixture("s")
    var count atomic.Int32
    server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        count.Add(1)
        op:=strings.TrimPrefix(r.URL.Path,"/nodes/v1/")
        user,pass,ok:=r.BasicAuth()
        candidate:=op=="commit"||op=="status"
        if !ok||user!="aud"||pass!=old&&!candidate||pass!=next&&candidate||r.Method!="POST"||r.Header.Get("Content-Type")!="application/json"{t.Error("wrong authentication or method")}
        raw,_:=io.ReadAll(r.Body)
        var body map[string]string
        if json.Unmarshal(raw,&body)!=nil||body["node_id"]!=node||strings.Contains(string(raw),old){t.Error("invalid request")}
        if op=="refresh"||op=="cancel"{
            if len(body)!=2||body["secret"]!=next{t.Error("missing candidate")}
        }else if len(body)!=1{t.Error("unexpected body fields")}
        switch op{
        case "status","refresh":
            fmt.Fprintf(w,`{"node_id":"%s","issuer":"https://public","origin":"https://public","audience":"aud","name":"lab","console_tenants":[],"seen_ms":45,"server_ms":47,"pending":true,"online":true,"ready":1,"slots":2,"tasks":0}`,node)
        case "commit","cancel","unbind":w.WriteHeader(204)
        default:t.Error("unexpected endpoint")
        }
    }))
    defer server.Close()
    c:=Config{Secret:old,NodeID:node,Audience:"aud",IntrospectionURL:server.URL+nodeIntrospection}
    for _,op:=range []string{"refresh","status","commit","cancel","unbind"}{
        c.Secret=old;secret:=""
        if op=="status"||op=="commit"{c.Secret=next}
        if op=="refresh"||op=="cancel"{secret=next}
        state,err:=nodeAction(c,op,secret,server.Client().Transport)
        if err!=nil{t.Fatal(op,err)}
        if (op=="refresh"||op=="status")&&(!state.Pending||state.Seen!=45||state.Ready!=1||state.Name!="lab"){t.Fatal("invalid status")}
    }
    c.IntrospectionURL=server.URL+"/oauth/introspect"
    if _,err:=nodeAction(c,"status","",server.Client().Transport);err==nil||count.Load()!=5{t.Error("accepted alternate prefix")}
}

func TestNodeControlFailsClosed(t *testing.T){
    var calls atomic.Int32
    s:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        if r.URL.Path!="/nodes/v1/status"{t.Error("followed redirect")}
        switch calls.Add(1){
        case 1:http.Redirect(w,r,"/leak",307)
        case 2:w.WriteHeader(401)
        case 3:w.WriteHeader(409)
        case 4:w.WriteHeader(503)
        }
        fmt.Fprint(w,"sensitive")
    }))
    defer s.Close()
    c:=Config{NodeID:nodeFixture("n"),Secret:nodeFixture("s"),Audience:"aud",IntrospectionURL:s.URL+nodeIntrospection}
    for _,expected:=range []error{nil,ErrNodeUnauthorized,ErrNodeConflict,ErrNodeUncertain,nil}{
        _,err:=nodeAction(c,"status","",s.Client().Transport)
        if err==nil||expected!=nil&&!errors.Is(err,expected)||strings.Contains(err.Error(),"sensitive"){t.Fatal("unsafe error")}
    }
}
