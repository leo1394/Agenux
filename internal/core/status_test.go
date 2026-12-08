package core

import (
    "context"
    "testing"
    "time"
)

func TestActivityCountsDetachedLivePTYAndExcludesOtherPrincipal(t *testing.T){
    s,p:=terminalFixture(t)
    sid,err:=s.sessions.Open(p);if err!=nil{t.Fatal(err)}
    job,err:=s.terminals.launch(context.Background(),p,sid,80,24,"[]");if err!=nil{t.Fatal(err)}
    s.terminals.jobs[p.ID+":"+sid]=job
    other:=p;other.ID="00000000-0000-4000-8000-000000000099"
    foreign,err:=s.terminals.launch(context.Background(),other,sid,80,24,"[]");if err!=nil{t.Fatal(err)}
    s.terminals.jobs[other.ID+":"+sid]=foreign
    status,err:=s.activityStatus(p)
    if err!=nil||status["openTerminals"]!=1||status["terminalAttachments"]!=0||status["nativeTaskActivity"]!="unknown"||status["activeRpcTurns"]!=0{t.Fatal(status,err)}
    ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second);defer cancel();job.Shutdown(ctx)
    select{case <-job.Done():case <-ctx.Done():t.Fatal("PTY did not stop")}
    status,err=s.activityStatus(p);if err!=nil||status["openTerminals"]!=0{t.Fatal(status,err)}
}
