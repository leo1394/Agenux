package task

import (
    "context"
    "testing"
)
func TestMigratedStatusCursorDoesNotReplayAttemptProgress(t *testing.T){
    l,_:=testLedger(t);g:=issue(t,l);created:=submit(t,l,g,"migrated")
    active,err:=l.Claim();if err!=nil{t.Fatal(err)}
    if err=l.Finish(created.ID,active.AttemptID,"result","","none");err!=nil{t.Fatal(err)}
    err=l.change(func(d *document)error{
        task:=&d.Tasks[0];task.StatusEvents=append([]Event(nil),task.Events...)
        progress:=task.Events[1];progress.Seq=3
        completed:=task.Events[2];completed.Seq=4
        task.Events=append(task.Events[:2],progress,completed);d.NextSeq=4
        return nil
    });if err!=nil{t.Fatal(err)}
    value,err:=l.A2A(context.Background(),owner,g.GrantID,g.Credential,"a2x.events",params(map[string]any{"id":created.ID,"after":7}));if err!=nil{t.Fatal(err)}
    if len(value.(map[string]any)["events"].([]any))!=0{t.Fatal("status cursor replayed attempt-only progress")}
    loaded,err:=l.Get(owner,created.ID);if err!=nil||len(loaded.Events)!=4||len(statusEvents(loaded))!=3{t.Fatal("dual stream lost",err)}
    next:=submit(t,l,g,"after-migration");if next.Events[0].Seq<=4{t.Fatal("new task reused legacy sequence")}
}
