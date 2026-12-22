package consumerhttp

import (
    "agenux-cli/internal/core"
    "context"
    "encoding/json"
    "net"
    "net/http"
    "net/http/httptest"
    "os"
    "path/filepath"
    "strings"
    "testing"
)

func TestDirectAgentStatusIsolation(t *testing.T){
    dir,err:=os.MkdirTemp("/tmp","agent-");if err!=nil{t.Fatal(err)}
    defer os.RemoveAll(dir)
    root:=filepath.Join(dir,"state")
    service,err:=core.OpenTextService("resource",root,&testCLIBroker{root:root,audience:"resource"},core.Limits{})
    if err!=nil{t.Fatal(err)}
    defer service.Close()
    c:=Config{Audience:"resource",Issuer:"https://issuer.test",Secret:strings.Repeat("s",32),IntrospectionSocket:dir+"/issuer.sock",ConsoleTenants:[]string{"tenant"}}
    if srv,e:=DirectStatus(c,service);e!=nil||srv!=nil{t.Fatal("status listener enabled by default")}
    c.AgentStatusSocket=dir+"/status.sock"
    public,err:=Handler(c,"https://ai.test",service);if err!=nil{t.Fatal(err)}
    w:=httptest.NewRecorder()
    public.ServeHTTP(w,httptest.NewRequest("POST",statusPath,strings.NewReader("{}")))
    if w.Code!=404{t.Fatal("public agent status route")}
    if err=os.Chmod(dir,0770);err!=nil{t.Fatal(err)}
    if _,e:=DirectStatus(c,service);e==nil{t.Fatal("group-writable socket directory")}
    if err=os.Chmod(dir,0700);err!=nil{t.Fatal(err)}
    server,err:=DirectStatus(c,service);if err!=nil{t.Fatal(err)}
    defer server.Close()
    if st,e:=os.Stat(c.AgentStatusSocket);e!=nil||st.Mode().Perm()!=0660{t.Fatal("status socket permissions")}
    if _,e:=DirectStatus(c,service);e==nil{t.Fatal("replaced a live listener")}
    transport:=&http.Transport{DisableKeepAlives:true,DialContext:func(ctx context.Context,_,_ string)(net.Conn,error){
        return (&net.Dialer{}).DialContext(ctx,"unix",c.AgentStatusSocket)
    }}
    for _,tc:=range []struct{path,body string;code int}{
        {"/v1/sessions","{}",404},
        {statusPath,`{"Refs":["bad"]}`,400},
        {statusPath,`{"StateDir":"other"}`,400},
        {statusPath,"{}",200},
    }{
        req,_:=http.NewRequest("POST","http://localhost"+tc.path,strings.NewReader(tc.body))
        resp,e:=transport.RoundTrip(req);if e!=nil{t.Fatal(e)}
        defer resp.Body.Close()
        if resp.StatusCode!=tc.code{t.Fatal(tc.path,resp.StatusCode)}
        if tc.code==200{
            var result struct{Agents []agentReport}
            if json.NewDecoder(resp.Body).Decode(&result)!=nil||len(result.Agents)!=1{t.Fatal("direct report")}
            a:=result.Agents[0]
            if a.Status==nil||a.Status.Mode!=core.SlotExclusive||a.Status.Free!=a.Status.Slots||a.Status.Instance!="pi-main"{t.Fatal("direct capacity")}
        }
    }
}
