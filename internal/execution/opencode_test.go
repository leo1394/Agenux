//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/adapter"
    "context"
    "fmt"
    "net"
    "net/http"
    "os"
    "path/filepath"
    "strings"
    "testing"
    "time"
)

func TestOpenCodeServiceHelper(t *testing.T){
    if os.Getenv("AGENUX_OC_FIXTURE")!="1"{return}
    if os.Getenv("OPENCODE_SERVER_USERNAME")!="agenux"||len(os.Getenv("OPENCODE_SERVER_PASSWORD"))!=64{os.Exit(90)}
    listener,err:=net.Listen("tcp","127.0.0.1:0");if err!=nil{os.Exit(91)};defer listener.Close()
    address:="http://"+listener.Addr().String();split:=strings.LastIndex(address,":")+2
    fmt.Print(address[:split]);time.Sleep(20*time.Millisecond);fmt.Println(address[split:])
    http.Serve(listener,http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        user,pass,ok:=r.BasicAuth();if !ok||user!="agenux"||pass!=os.Getenv("OPENCODE_SERVER_PASSWORD")||r.Method!="POST"||r.URL.Path!="/session"{w.WriteHeader(401);return}
        fmt.Fprint(w,`{"id":"ses_native_fixture"}`)
    }))
}
func TestLocalOpenCodeCreatorOwnsServiceLifetime(t *testing.T){
    root:=t.TempDir();program:=filepath.Join(root,"opencode-fixture")
    quote:=func(s string)string{return "'"+strings.ReplaceAll(s,"'","'\\''")+"'"}
    script:="#!/bin/sh\n[ \"$1\" = serve ] || exit 92\nexec "+quote(os.Args[0])+" -test.run=^TestOpenCodeServiceHelper$\n"
    if err:=os.WriteFile(program,[]byte(script),0700);err!=nil{t.Fatal(err)}
    ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
    id,err:=CreateLocalOpenCode(ctx,adapter.Plan{Executable:program,Directory:root,Environment:[]string{"AGENUX_OC_FIXTURE=1","OPENCODE_SERVER_PASSWORD=must-be-replaced"}})
    if err!=nil||id!="ses_native_fixture"{t.Fatal(id,err)}
}
func TestEndpointRequiresCompletePort(t *testing.T){
    if nativeEndpoint.MatchString("http://127.0.0.1:12"){t.Fatal("partial port accepted")}
    if !nativeEndpoint.MatchString("http://127.0.0.1:12345\n"){t.Fatal("complete port rejected")}
}
