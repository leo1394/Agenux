package task

import (
    "encoding/json"
    "testing"
)
func TestAttemptHistorySeparatesAttemptsAndReplacementUsage(t *testing.T){
    task:=Task{ID:"fixed",Events:[]Event{
        {Seq:1,State:"queued",At:1000},
        {Seq:2,State:"working",AttemptID:"one",At:1100},
        {Seq:3,State:"working",AttemptID:"one",At:1200,Usage:json.RawMessage(`{"output":2}`)},
        {Seq:4,State:"auth",AttemptID:"one",At:1300,Reason:"PROVIDER_AUTH_REQUIRED",Usage:json.RawMessage(`{"output":3}`)},
        {Seq:5,State:"queued",At:1500},
        {Seq:6,State:"working",AttemptID:"two",At:1600},
        {Seq:7,State:"completed",AttemptID:"two",At:1800,Usage:json.RawMessage(`{"output":4}`)},
    }}
    rows,timing:=attemptHistory(task,2000)
    if len(rows)!=2||timing.QueuedMS!=200||timing.ExecutionMS!=400||timing.WaitingMS!=200{t.Fatal("timing mixed attempts")}
    if rows[0].ExecutionMS!=200||*rows[0].EndedAt!=1300||*rows[0].EndReason!="PROVIDER_AUTH_REQUIRED"||string(rows[0].Usage)!=`{"output":3}`{t.Fatal("first attempt overwritten")}
    if rows[1].WaitingMS!=200||rows[1].QueuedMS!=100||string(rows[1].Usage)!=`{"output":4}`{t.Fatal("continued attempt mismatch")}
    _,backward:=attemptHistory(Task{Events:[]Event{{State:"working",At:3000}}},2000);if backward.ExecutionMS!=0{t.Fatal("negative elapsed time")}
}
