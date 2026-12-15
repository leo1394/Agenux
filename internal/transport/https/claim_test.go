package consumerhttp

import (
    "agenux-cli/internal/identity"
    sessions "agenux-cli/internal/session"
    "os"
    "path/filepath"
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
    src:=manager("guest","session:read chat:send","app","a",&yes,0)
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
    id:=randomID()
    path:=filepath.Join(root,src.Owner(),id+".json")
    if err:=os.Mkdir(filepath.Dir(path),0700);err!=nil{t.Fatal(err)}
    row:=sessions.TextSession{ID:id,Turns:[]sessions.TextTurn{{ID:"message",Status:"running",Input:"old"}}}
    if err:=sessions.SaveText(path,row);err!=nil{t.Fatal(err)}
    if dst.ClaimText(root,id,src)!=sessions.ErrTextBusy{t.Fatal("moved active session")}
    row.Turns[0].Status="done"
    if err:=sessions.SaveText(path,row);err!=nil{t.Fatal(err)}
    for i:=0;i<2;i++{
        if dst.ClaimText(root,id,src)!=nil{t.Fatal("transfer failed")}
    }
    if _,err:=os.Stat(path);!os.IsNotExist(err){t.Fatal("guest retained access")}
    if dst.ClaimText(root,id,other)!=sessions.ErrNotFound || other.ClaimText(root,id,src)!=sessions.ErrNotFound{t.Fatal("unrelated claim")}
    after,err:=sessions.ReadText(filepath.Join(root,dst.Owner(),id+".json"))
    if err!=nil || after.Turns[0].Input!="old"{t.Fatal("history lost")}
}

func randomID()string{
    var b [24]byte
    if _,err:=rand.Read(b[:]);err!=nil{panic(err)}
    return base64.RawURLEncoding.EncodeToString(b[:])
}
