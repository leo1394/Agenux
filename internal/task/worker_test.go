package task

import (
    "context"
    "testing"
    "time"
)
func TestWorkerRevocationCancelsExecutionWithoutPublishing(t *testing.T){
    l,_:=testLedger(t);g:=issue(t,l);v:=submit(t,l,g,"one");started:=make(chan struct{});stopped:=make(chan struct{})
    worker,err:=NewWorker(l,map[string]Executor{"report":func(ctx context.Context,in Input)(Outcome,error){close(started);<-ctx.Done();close(stopped);return Outcome{Artifact:"must not publish",SideEffect:"unknown"},nil}});if err!=nil{t.Fatal(err)}
    ctx,cancel:=context.WithCancel(context.Background());defer cancel();done:=make(chan error,1);go func(){done<-worker.Run(ctx)}()
    select{case <-started:case <-time.After(5*time.Second):t.Fatal("not started")}
    if err=l.Revoke(owner,g.GrantID);err!=nil{t.Fatal(err)}
    select{case <-stopped:case <-time.After(5*time.Second):t.Fatal("not canceled")}
    cancel();if err=<-done;err!=nil{t.Fatal(err)}
    got,err:=l.Get(owner,v.ID);if err!=nil||got.State!="canceled"||got.Artifact!=""{t.Fatal(got,err)}
    if err=worker.Run(context.Background());err!=ErrState{t.Fatal("worker restarted",err)}
}
func TestWorkerShutdownRecordsUnknownEffects(t *testing.T){
    l,_:=testLedger(t);g:=issue(t,l);v:=submit(t,l,g,"one");started:=make(chan struct{})
    worker,err:=NewWorker(l,map[string]Executor{"report":func(ctx context.Context,in Input)(Outcome,error){close(started);<-ctx.Done();return Outcome{},ctx.Err()}});if err!=nil{t.Fatal(err)}
    ctx,cancel:=context.WithCancel(context.Background());done:=make(chan error,1);go func(){done<-worker.Run(ctx)}()
    select{case <-started:case <-time.After(5*time.Second):t.Fatal("not started")};cancel();if err=<-done;err!=nil{t.Fatal(err)}
    got,err:=l.Get(owner,v.ID);if err!=nil||got.State!="failed"||got.Failure.Code!="WORKER_INTERRUPTED"||got.Failure.SideEffect!="unknown"{t.Fatal(got,err)}
}
