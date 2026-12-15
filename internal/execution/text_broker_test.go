package execution

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "context"
    "os"
    "path/filepath"
    "testing"
    "time"
)

func TestTextBrokerRejectsWrongResource(t *testing.T){
    root:=t.TempDir()
    subject:=identity.ConsumerSubject("issuer","tenant","app","owner","resource","session:create session:read chat:send",time.Now().Add(time.Hour))
    m:=session.Bind(subject,identity.Consumer,"resource")
    id,err:=m.CreateText(root);if err!=nil{t.Fatal(err)}
    h,err:=m.Text(root,id,identity.SendText);if err!=nil{t.Fatal(err)}
    if !h.CanSend(root,"resource",id)||h.CanSend(root,"wrong",id)||h.CanSend(t.TempDir(),"resource",id){t.Fatal("handle binding")}
    row:=session.TextSession{ID:id,Turns:[]session.TextTurn{{Status:"running",Input:"forged"}}}
    rt:=TextRuntime{Agent:"pi",Instance:"pi-main",instanceID:testBindingID,Model:"test"}
    b:=&TextBroker{instance:"resource",root:root,runtime:rt,limit:1,acquire:func()(TextRuntime,func(),error){return rt,func(){},nil}}
    bind:=func(string,string)error{t.Fatal("unexpected binding");return nil}
    emit:=func(string)error{t.Fatal("model called");return nil}
    if _,err=b.Begin(h,"wrong");err!=ErrIsolation{t.Fatal("wrong session",err)}
    first,err:=b.Begin(h,id);if err!=nil{t.Fatal(err)}
    if _,err=b.Begin(h,id);err!=session.ErrLimit{t.Fatal("duplicate admission",err)}
    if e:=first.Complete(context.Background(),&row,bind,emit);e!=ErrIsolation{t.Fatal("accepted forged history",e)}
    first.Close();first.Close()
    next,err:=b.Begin(h,id);if err!=nil{t.Fatal(err)}
    defer next.Close()
    row.Agent="codex";row.Model=adapter.AstraBaseline
    if e:=session.SaveText(h.Path(),row);e!=nil{t.Fatal(e)}
    if e:=next.Complete(context.Background(),&row,bind,emit);e!=ErrIsolation{t.Fatal("accepted agent change",e)}
    if err=os.Rename(filepath.Dir(h.Path()),filepath.Join(root,"moved"));err!=nil{t.Fatal(err)}
    if err=os.Symlink("moved",filepath.Dir(h.Path()));err!=nil{t.Fatal(err)}
    if _,err=m.Text(root,id,identity.SendText);err==nil{t.Fatal("followed symlink")}
}

