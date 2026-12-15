package a2x

import (
    "context"
    "encoding/json"
    "testing"
)

func TestRequestQueueBudgets(t *testing.T){
    q:=newRequestQueue()
    large:=incoming{params:make(json.RawMessage,512<<10)}
    small:=incoming{method:json.RawMessage(`"terminal.input"`)}
    for i:=0;i<32;i++{if !q.try(large){t.Fatal("refused payload within 16 MiB")}}
    if q.try(incoming{params:json.RawMessage("0")}){t.Fatal("exceeded 16 MiB by one byte")}
    q.pop()
    if !q.try(large){t.Fatal("byte budget not restored")}
    for i:=0;i<32;i++{q.pop()}
    for i:=0;i<RequestWindow;i++{if !q.try(small){t.Fatal("small frame refused")}}
    if q.try(small){t.Fatal("exceeded item budget")}
    ctx,cancel:=context.WithCancel(context.Background());cancel()
    if q.wait(ctx,small,&Control{}){t.Fatal("accepted after shutdown")}
    q.pop()
    if !q.wait(context.Background(),small,&Control{}){t.Fatal("failed to resume")}
}
