package a2x

import (
    "context"
    "encoding/json"
    "sync/atomic"
    "time"
)

// One reader, one serial dispatcher. Retain only the fields dispatch consumes.
// Bound queued payload per connection independently of the single-frame limit.
const RequestWindow=256
const requestBytes=16<<20

type incoming struct{
    id,method,params json.RawMessage
}
func(r incoming)size()int64{return int64(len(r.id)+len(r.method)+len(r.params))}

type requestQueue struct{
    items chan incoming
    space chan struct{}
    used atomic.Int64
}
func newRequestQueue()*requestQueue{
    return &requestQueue{items:make(chan incoming,RequestWindow),space:make(chan struct{},1)}
}
func(q *requestQueue)try(r incoming)bool{
    n:=r.size()
    if q.used.Load()+n>requestBytes{return false}
    q.used.Add(n)
    select{
    case q.items<-r:return true
    default:q.used.Add(-n);return false
    }
}
func(q *requestQueue)pop()(incoming,bool){
    r,ok:=<-q.items
    if ok{
        q.used.Add(-r.size())
        select{case q.space<-struct{}{}:default:}
    }
    return r,ok
}

// Notifications have no error reply. Apply bounded backpressure instead of
// dropping input, reordering resize events or spawning a goroutine per frame.
func(q *requestQueue)wait(ctx context.Context,r incoming,calls *Control)bool{
    var method string
    if json.Unmarshal(r.method,&method)!=nil||method==""{return false}
    timer:=time.NewTimer(5*time.Second);defer timer.Stop()
    for{
        // A bound RPC turn cannot own a live PTY. Refuse stale terminal
        // notifications here so its tool replies and cancellation can pass.
        if (method=="terminal.input"||method=="terminal.resize")&&calls.InTurn!=nil&&calls.InTurn(){return true}
        select{
        case <-calls.TurnStarted:
        case <-q.space:if q.try(r){return true}
        case <-ctx.Done():return false
        case <-timer.C:return false
        }
    }
}
