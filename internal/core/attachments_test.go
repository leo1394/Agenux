package core

import (
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "context"
    "strings"
    "testing"
    "time"
)

func TestAttachmentAuthorization(t *testing.T){
    g,err:=OpenTextService("app",t.TempDir()+"/state",sessionBroker{},Limits{});if err!=nil{t.Fatal(err)}
    defer g.Close()
    bind:=func(id,scope string)session.Manager{
        sub:=identity.ConsumerSubject("issuer","tenant","client",id,"app","session:read session:create chat:send "+scope,time.Now().Add(time.Hour))
        guest:=id=="alice"
        return session.Bind(sub.WithClaimProof("client","device",&guest,time.Now().Unix()),identity.Consumer,"app")
    }
    full:="attachment:read attachment:upload attachment:delete"
    m:=bind("alice",full);restricted:=bind("alice","")
    c,err:=g.Capabilities(m);if err!=nil||c.Modes["text/plain"]!="native"{t.Fatal("mode discovery",err)}
    c.Modes["audio/wav"]="native"
    restrictedCaps,err:=g.Capabilities(restricted)
    if err!=nil||len(restrictedCaps.Modes)!=0||restrictedCaps.Upload{t.Fatal("restricted discovery")}
    c,err=g.Capabilities(m);if err!=nil||len(c.Modes)!=1{t.Fatal("mutable capability policy")}
    id,err:=g.Create(m);if err!=nil{t.Fatal(err)}
    upload:=func(who session.Manager,live bool)(attachment.Metadata,error){
        return g.Upload(context.Background(),who,id,"key","text/plain",attachment.Digest([]byte("private")),strings.NewReader("private"),func(context.Context)bool{return live})
    }
    if _,err=upload(restricted,true);err!=identity.ErrRevoked{t.Fatal("text token",err)}
    if _,err=upload(m,false);err!=identity.ErrRevoked{t.Fatal("revoked transfer",err)}
    if _,err=upload(bind("bob",full),true);err!=session.ErrNotFound{t.Fatal("wrong user",err)}
    f,err:=upload(m,true);if err!=nil{t.Fatal(err)}
    if err=g.Claim(bind("account",full),m,id);err!=session.ErrTextBusy{t.Fatal("claim leaked attachment",err)}
    parts:=[]attachment.Part{{Type:"attachment",ID:f.ID}}
    if _,err=g.SubmitParts(restricted,id,"key",parts,func(context.Context)bool{return true});err!=identity.ErrRevoked{t.Fatal("unscoped send",err)}
    if err=g.DeleteAttachment(restricted,id,f.ID);err!=identity.ErrRevoked{t.Fatal("unscoped delete",err)}
    if err=g.DeleteAttachment(m,id,f.ID);err!=nil{t.Fatal(err)}
    if err=g.Claim(bind("account",full),m,id);err!=nil{t.Fatal("claim after cleanup",err)}
}
