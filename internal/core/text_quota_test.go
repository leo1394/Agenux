package core

import (
    "agenux-cli/internal/session"
    "testing"
)

func TestAdmission(t *testing.T){
    limits:=Limits{App:Limit{MaxConcurrent:1},Owner:Limit{DailyTurns:1},Tenant:Limit{DailyBudgetMicros:25},TurnCostMicros:10}
    root:=t.TempDir()
    open:=func()*TextService{
        g:=&TextService{root:root,limits:limits}
        if err:=g.loadUsage();err!=nil{t.Fatal(err)}
        return g
    }
    g:=open()
    check:=func(client,user string,want error)func(){
        release,status:=g.reserve("t",client,user)
        if status!=want{t.Fatalf("got %v expected %v",status,want)}
        return release
    }
    done:=check("c","alice",nil)
    check("c","bob",session.ErrLimit)
    done()
    g=open()
    check("c","alice",session.ErrLimit)
    check("c","bob",nil)()
    check("d","carol",session.ErrLimit)
}
