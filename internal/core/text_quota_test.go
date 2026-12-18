package core

import (
    "agenux-cli/internal/session"
    "agenux-cli/internal/identity"
    "os"
    "time"
    "testing"
)

func TestAdmission(t *testing.T){
    limits:=Limits{App:Limit{MaxConcurrent:1},Owner:Limit{DailyTurns:1},Tenant:Limit{DailyBudgetMicros:25},TurnCostMicros:10}
    root:=t.TempDir()
    if err:=os.Chmod(root,0700);err!=nil{t.Fatal(err)}
    b:=&multiplexBroker{started:make(chan struct{}),block:make(chan struct{})}
    open:=func()*TextService{
        g,err:=OpenTextService("resource",root,b,limits)
        if err!=nil{t.Fatal(err)}
        return g
    }
    g:=open()
    check:=func(client,user,input string,want error){
        sub:=identity.ConsumerSubject("issuer","t",client,user,"resource","session:create session:read chat:send",time.Now().Add(time.Hour))
        m:=session.Bind(sub,identity.Consumer,"resource")
        id,err:=g.Create(m);if err!=nil{t.Fatal(err)}
        if _,err=g.Submit(m,id,"key",input,muxCurrent);err!=want{t.Fatalf("got %v expected %v",err,want)}
        if want==nil&&input!="block"{muxEvents(t,g,m,id)}
    }
    check("c","alice","block",nil)
    select{case <-b.started:case <-time.After(3*time.Second):t.Fatal("not running")}
    check("c","bob","test",session.ErrLimit)
    close(b.block)
    g.Close()
    g=open();defer g.Close()
    check("c","alice","test",session.ErrLimit)
    check("c","bob","test",nil)
    check("d","carol","test",session.ErrLimit)
}
