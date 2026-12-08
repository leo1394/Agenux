package task

import "encoding/json"

type AttemptHistory struct{
    TaskID string `json:"taskId"`
    AttemptID string `json:"attemptId"`
    StartedAt int64 `json:"startedAt"`
    EndedAt *int64 `json:"endedAt"`
    State string `json:"state"`
    EndReason *string `json:"endReason"`
    ExecutionMS int64 `json:"executionMs"`
    QueuedMS int64 `json:"queuedMs"`
    WaitingMS int64 `json:"waitingMs"`
    Usage json.RawMessage `json:"usage"`
}
type Timing struct{QueuedMS int64 `json:"queuedMs"`;ExecutionMS int64 `json:"executionMs"`;WaitingMS int64 `json:"waitingMs"`}
func attemptHistory(t Task,now int64)([]AttemptHistory,Timing){
    attempts:=[]AttemptHistory{};timing:=Timing{};active:=-1;var queued,waiting int64
    for i,e:=range t.Events{
        end:=now;if i+1<len(t.Events){end=t.Events[i+1].At};elapsed:=end-e.At;if elapsed<0{elapsed=0}
        if e.State=="queued"{timing.QueuedMS+=elapsed;queued+=elapsed}
        if e.State=="input"||e.State=="auth"{timing.WaitingMS+=elapsed;waiting+=elapsed}
        if e.State=="working"{
            timing.ExecutionMS+=elapsed
            if active<0||attempts[active].AttemptID!=e.AttemptID{attempts=append(attempts,AttemptHistory{TaskID:t.ID,AttemptID:e.AttemptID,StartedAt:e.At,State:e.State,QueuedMS:queued,WaitingMS:waiting});active=len(attempts)-1;queued=0;waiting=0}
            attempts[active].ExecutionMS+=elapsed
        }
        if active>=0{
            row:=&attempts[active];if len(e.Usage)>0&&string(e.Usage)!="null"{row.Usage=append(json.RawMessage(nil),e.Usage...)}
            if e.State!="working"{at:=e.At;reason:=e.Reason;if reason==""{reason=e.State};row.EndedAt=&at;row.State=e.State;row.EndReason=&reason;active=-1}
        }
    };return attempts,timing
}
