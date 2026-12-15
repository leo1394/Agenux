package core

import (
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "context"
    "os"
    "testing"
    "time"
)

type sessionBroker struct{}
func(sessionBroker)Binding()(string,string,string){return "pi-main","1440ccba-26d1-4be1-891f-ef9849f54519","pi"}
func(sessionBroker)InputMedia()[]string{return []string{"text/plain"}}
func(sessionBroker)InputModes()map[string]string{return map[string]string{"text/plain":"native"}}
func(b sessionBroker)BeginInput(session.TextHandle,string,[]attachment.File)(execution.TextInvocation,error){return b,nil}
func(sessionBroker)Complete(context.Context,*session.TextSession,func(string,string)error,func(string)error)error{
    panic("revoked turn reached the CLI")
}
func(sessionBroker)Close(){}

func TestTextServiceOwnershipRecoveryAndAdmission(t *testing.T){
    root:=t.TempDir()
    if err:=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
    open:=func()(*TextService,error){
        return OpenTextService("resource",root,sessionBroker{},Limits{Owner:Limit{DailyTurns:1}})
    }
    subject:=func(issuer,tenant,app,owner string)session.Manager{
        s:=identity.ConsumerSubject(issuer,tenant,app,owner,"resource","session:create session:read chat:send",time.Now().Add(time.Hour))
        anonymous:=owner=="owner"
        return session.Bind(s.WithClaimProof("client","key",&anonymous,time.Now().Unix()),identity.Consumer,"resource")
    }
    m:=subject("issuer","tenant","app","owner")
    g,err:=open();if err!=nil{t.Fatal(err)}
    if second,e:=open();e==nil{second.Close();t.Fatal("accepted concurrent writer")}
    if _,e:=g.Create(session.Manager{});e==nil{t.Fatal("unbound manager")}
    id,err:=g.Create(m);if err!=nil{t.Fatal(err)}
    for _,other:=range []session.Manager{
        subject("other","tenant","app","user"),
        subject("issuer","other","app","user"),
        subject("issuer","tenant","other","user"),
    }{
        if _,e:=g.Events(other,id,&TextCursor{});e==nil{t.Fatal("cross-application read")}
        if e:=g.Claim(other,m,id);e==nil{t.Fatal("cross-application claim")}
    }
    revoked:=func(context.Context)bool{return false}
    message,err:=g.Submit(m,id,"key","question",revoked);if err!=nil{t.Fatal(err)}
    g.Close()
    if _,e:=g.Create(m);e==nil{t.Fatal("closed service accepted work")}
    h,err:=m.Text(root,id,identity.ReadSession);if err!=nil{t.Fatal(err)}
    row,err:=session.ReadText(h.Path());if err!=nil||len(row.Turns)!=1||row.Turns[0].Status!="error"{t.Fatal("revoked turn",err)}
    row.Turns[0].Status="running"
    if err=session.SaveText(h.Path(),row);err!=nil{t.Fatal(err)}
    g,err=open();if err!=nil{t.Fatal(err)}
    defer g.Close()
    if retry,e:=g.Submit(m,id,"key","question",revoked);e!=nil||retry!=message{t.Fatal("retry",e)}
    if _,e:=g.Submit(m,id,"key","changed",revoked);e!=session.ErrTextBusy{t.Fatal("conflicting retry",e)}
    if _,e:=g.Submit(m,id,"new","question",revoked);e!=session.ErrLimit{t.Fatal("lost quota",e)}
    cursor:=&TextCursor{}
    events,err:=g.Events(m,id,cursor)
    if err!=nil||len(events)!=1||events[0].Kind!="error"||events[0].Message!=message{t.Fatal("recovery",err)}
    cursor.Last=events[0].Cursor
    if items,e:=g.Events(m,id,cursor);e!=nil||len(items)!=0{t.Fatal("cursor replay",e)}
    cursor.Last="invalid"
    if _,e:=g.Events(m,id,cursor);e!=ErrTextCursor{t.Fatal("foreign cursor",e)}
}

func TestTextStatePinsSystemRuntime(t *testing.T){
    root:=t.TempDir()
    pin:=func(name,id string)error{return pinTextInstance(root,"audience",name,id,"codex")}
    if err:=pin("codex-main","original");err!=nil{t.Fatal(err)}
    if err:=pin("codex-main","original");err!=nil{t.Fatal("restart",err)}
    if pin("codex-main","replacement")==nil||pin("renamed","original")==nil||pin("","")==nil{t.Fatal("changed runtime owner")}
    if err:=os.WriteFile(root+"/runtime-instance.json",[]byte("{}"),0600);err!=nil{t.Fatal(err)}
    if pin("codex-main","original")==nil{t.Fatal("incomplete binding")}
}
