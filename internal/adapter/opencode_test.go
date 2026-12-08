package adapter

import (
    "context"
    "fmt"
    "net/http"
    "net/http/httptest"
    "strings"
    "sync/atomic"
    "testing"
)

func TestOpenCodeAuthenticatedCreation(t *testing.T){
    var calls atomic.Int32
    server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        calls.Add(1);user,pass,ok:=r.BasicAuth()
        if !ok||user!="fixture"||pass!="synthetic-secret"||r.Method!="POST"||r.URL.Path!="/session"||r.URL.Query().Get("directory")!="/isolated/a b"{t.Error("invalid native request");w.WriteHeader(401);return}
        fmt.Fprint(w,`{"id":"ses_created","directory":"/isolated/a b"}`)
    }));defer server.Close()
    creator,err:=OpenCodeCreator(server.URL,"fixture","synthetic-secret");if err!=nil{t.Fatal(err)}
    id,err:=creator(context.Background(),Plan{Directory:"/isolated/a b"});if err!=nil||id!="ses_created"||calls.Load()!=1{t.Fatal(id,err,calls.Load())}
}
func TestOpenCodeRejectsRedirectAndInvalidResponse(t *testing.T){
    for _,kind:=range []string{"redirect","auth","large","id","directory"}{t.Run(kind,func(t *testing.T){
        var calls atomic.Int32
        server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
            calls.Add(1)
            switch kind{
            case "redirect":w.Header().Set("Location","http://127.0.0.1:1/secret");w.WriteHeader(302)
            case "auth":w.WriteHeader(401)
            case "large":fmt.Fprint(w,strings.Repeat(" ",65537))
            case "id":fmt.Fprint(w,`{"id":"../outside"}`)
            case "directory":fmt.Fprint(w,`{"id":"ses_ok","directory":"/other"}`)
            }
        }));defer server.Close()
        creator,err:=OpenCodeCreator(server.URL,"fixture","synthetic-secret");if err!=nil{t.Fatal(err)}
        _,err=creator(context.Background(),Plan{Directory:"/isolated"});if err!=ErrNative||calls.Load()!=1{t.Fatal(err,calls.Load())}
    })}
}
func TestOpenCodeOnlyExplicitLoopbackEndpoints(t *testing.T){
    for _,endpoint:=range []string{"https://127.0.0.1:80","http://localhost:80","http://192.0.2.1:80","http://user:pass@127.0.0.1:80","http://127.0.0.1:80/x","http://127.0.0.1:80?x=1","http://127.0.0.1:0"}{
        if _,err:=OpenCodeCreator(endpoint,"fixture","secret");err!=ErrProfile{t.Fatal(endpoint,err)}
    }
}
