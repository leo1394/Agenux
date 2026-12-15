package consumerhttp

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/core"
    sessions "agenux-cli/internal/session"
    "bufio"
    "context"
    "encoding/json"
    "net/http"
    "net/http/httptest"
    "os"
    "path/filepath"
    "testing"
    "time"
)

func TestStreamRapidCompletion(t *testing.T){
    c:=claims{Active:true,Iss:"https://issuer.test",Aud:"instance",Sub:"subject",Client:"app",App:"app",Tenant:"t",Grant:"g",TokenType:"DPoP",Scope:"session:read",Exp:time.Now().Unix()+120}
    c.Cnf.JKT="key"
    issuer:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){json.NewEncoder(w).Encode(c)}))
    defer issuer.Close()
    instance,err:=core.ResolveInstance(identity.Consumer,c.Aud,"pi");if err!=nil{t.Fatal(err)}
    v:=&verifier{instance:instance,cfg:Config{Issuer:c.Iss,Audience:c.Aud,Applications:map[string]Application{"app":{"t","app"}}},client:*issuer.Client(),endpoint:issuer.URL}
    ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second)
    defer cancel()
    a,err:=v.inspect(ctx,"opaque","session:read")
    if err!=nil{t.Fatal(err)}
    root:=t.TempDir()
    if err=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
    svc,err:=core.OpenTextService(c.Aud,root,&testCLIBroker{root:root,audience:c.Aud},core.Limits{})
    if err!=nil{t.Fatal(err)}
    defer svc.Close()
    g:=gateway{auth:v,service:svc}
    row:=sessions.TextSession{ID:randomID(),Turns:[]sessions.TextTurn{{ID:randomID(),Status:"running"}}}
    path:=filepath.Join(root,a.owner,row.ID+".json")
    if err=os.Mkdir(filepath.Dir(path),0700);err!=nil{t.Fatal(err)}
    save:=func(){if err:=sessions.SaveText(path,row);err!=nil{t.Fatal(err)}}
    save()
    server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        r.SetPathValue("id",row.ID)
        g.stream(w,r,a)
    }))
    defer server.Close()
    req,_:=http.NewRequestWithContext(ctx,"GET",server.URL,nil)
    resp,err:=server.Client().Do(req)
    if err!=nil{t.Fatal(err)}
    defer resp.Body.Close()
    scan:=bufio.NewScanner(resp.Body)
    if !scan.Scan() || scan.Text()!=": live"{t.Fatal("missing heartbeat")}
    row.Turns[0].Chunks=[]string{"ok"}
    save()
    row.Turns[0].Status="done"
    save()
    for scan.Scan(){if scan.Text()=="event: done"{return}}
    t.Fatal("terminal event missing")
}
