package task

import "testing"

func TestActivityIncludesOldPendingTasksAndScopesPrincipal(t *testing.T){
    l,_:=testLedger(t);g:=issue(t,l);submit(t,l,g,"pending")
    // More than a page of newer terminal records must not hide pending work.
    for i:=0;i<101;i++{
        v,err:=l.Submit(owner,g.GrantID,g.Credential,"report",string(rune('a'+i)),"input");if err!=nil{t.Fatal(err)}
        if err=l.Cancel(owner,v.ID);err!=nil{t.Fatal(err)}
    }
    counts,err:=l.Activity(owner);if err!=nil||counts.Queued!=1||counts.Working!=0{t.Fatal(counts,err)}
    other:=owner;other.ID="33333333-3333-4333-8333-333333333333"
    if counts,err=l.Activity(other);err!=nil||counts!=(Activity{}){t.Fatal("cross-principal activity",counts,err)}
    active,err:=l.Claim();if err!=nil{t.Fatal(err)}
    if counts,err=l.Activity(owner);err!=nil||counts.Working!=1||counts.Queued!=0{t.Fatal(counts,err)}
    if err=l.Finish(active.ID,active.AttemptID,"","PROVIDER_AUTH_REQUIRED","none");err!=nil{t.Fatal(err)}
    if counts,err=l.Activity(owner);err!=nil||counts.Auth!=1||counts.Working!=0{t.Fatal(counts,err)}
}
