package consumerhttp

import (
    "agenux-cli/internal/identity"
    sessions "agenux-cli/internal/session"
    "os"
    "agenux-cli/internal/core"
    "context"
    "testing"
    "time"
    "crypto/rand"
    "encoding/base64"
)

func TestExplicitClaim(t *testing.T){
    yes,no:=true,false
    now:=time.Now().Unix()
    manager:=func(sub,scopes,client,thumb string,guest *bool,authTime int64)sessions.Manager{
        s:=identity.ConsumerSubject("issuer","tenant","app",sub,"api",scopes,time.Now().Add(time.Hour))
        return sessions.Bind(s.WithClaimProof(client,thumb,guest,authTime),identity.Consumer,"api")
    }
    scopes:="session:read session:create"
    src:=manager("guest","session:create session:read chat:send","app","a",&yes,0)
    dst:=manager("account",scopes,"app","a",&no,now)
    other:=manager("other","session:create session:read chat:send","app","a",&no,now)
    if !dst.CanClaim(src){t.Fatal("valid pair rejected")}
    for _,bad:=range []sessions.Manager{
        manager("account",scopes,"app","b",&no,now),manager("account",scopes,"other","a",&no,now),
        manager("account",scopes,"app","a",nil,now),manager("account",scopes,"app","a",&yes,now),
        manager("account",scopes,"app","a",&no,now-301),manager("account","session:create","app","a",&no,now),
    }{
        if bad.CanClaim(src){t.Fatal("invalid transfer permitted")}
    }
    root:=t.TempDir()
    if err:=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
    svc,err:=core.OpenTextService("api",root,&testCLIBroker{root:root,audience:"api"},core.Limits{})
    if err!=nil{t.Fatal(err)}
    defer svc.Close()
    id,err:=svc.Create(src);if err!=nil{t.Fatal(err)}
    release:=make(chan struct{})
    current:=func(ctx context.Context)bool{select{case <-release:return true;case <-ctx.Done():return false}}
    if _,err=svc.Submit(src,id,"one","first",current);err!=nil{t.Fatal(err)}
    if svc.Claim(dst,src,id)!=sessions.ErrTextBusy{t.Fatal("moved active session")}
    close(release)
    deadline:=time.Now().Add(3*time.Second)
    for{
        err=svc.Claim(dst,src,id)
        if err!=sessions.ErrTextBusy||time.Now().After(deadline){break}
        time.Sleep(time.Millisecond)
    }
    if err!=nil||svc.Claim(dst,src,id)!=nil{t.Fatal("transfer failed",err)}
    if _,err=svc.Events(src,id,&core.TextCursor{});err==nil{t.Fatal("guest retained access")}
    if svc.Claim(dst,other,id)==nil||svc.Claim(other,src,id)==nil{t.Fatal("unrelated claim")}
    after,err:=svc.Events(dst,id,&core.TextCursor{})
    if err!=nil||len(after)!=2||after[0].Text!="answer"||after[1].Kind!="done"{t.Fatal("history lost",err)}
}

func randomID()string{
    var b [24]byte
    if _,err:=rand.Read(b[:]);err!=nil{panic(err)}
    return base64.RawURLEncoding.EncodeToString(b[:])
}
