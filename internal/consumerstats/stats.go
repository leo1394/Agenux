// Package consumerstats collects process-wide counters without user labels.
package consumerstats

import (
    "context"
    "log"
    "sync/atomic"
    "time"
    "encoding/json"
)

var Connections,Streams,Queued,Executing,Waiting atomic.Int64
var Decisions,Requests,Tokens,Rejected,Failed,Completed atomic.Int64
var PeakRSSKiB atomic.Int64
var WarmIdle,WarmHits,WarmMisses,WarmFailures atomic.Int64
var AuthHeartbeats,AuthResets,AuthFallbacks,AuthSaved atomic.Int64
var QueueTime,FirstOutput,TokenLatency,ExecutionTime,ToolTime Histogram

type Histogram struct{ counts [10]atomic.Int64 }

func(h *Histogram)Observe(d time.Duration){
    i:=0
    for _,ms:=range []int64{10,50,100,500,1000,5000,10000,30000,90000}{
        if d.Milliseconds()<=ms{break}
        i++
    }
    h.counts[i].Add(1)
}

func(h *Histogram)take()(out [10]int64){
    for i:=range out{out[i]=h.counts[i].Swap(0)}
    return
}

func Usage(ctx context.Context,data []byte){
    var event struct{
        Usage struct{Total int64 `json:"total_tokens"`}
        Response struct{Usage struct{Total int64 `json:"total_tokens"`}}
    }
    if json.Unmarshal(data,&event)==nil{
        if n:=max(event.Usage.Total,event.Response.Usage.Total);n>0{
            Tokens.Add(n)
            if m,ok:=ctx.Value(meterKey{}).(*Meter);ok{m.Tokens.Add(n);m.Reported.Add(1)}
        }
    }
}

func Report(ctx context.Context){
    tick:=time.NewTicker(time.Minute)
    defer tick.Stop()
    for{
        select{
        case <-ctx.Done():return
        case <-tick.C:
            log.Printf("event=consumer-pool warm_idle=%d hits=%d cold=%d prepare_failed=%d auth_events=%d auth_resets=%d auth_fallbacks=%d heartbeat_saved=%d",
                WarmIdle.Load(),WarmHits.Swap(0),WarmMisses.Swap(0),WarmFailures.Swap(0),AuthHeartbeats.Swap(0),AuthResets.Swap(0),AuthFallbacks.Swap(0),AuthSaved.Swap(0))
            log.Printf("event=consumer-capacity connections=%d streams=%d queued=%d executing=%d waiting=%d auth_qps=%.2f rpm=%d tpm=%d peak_rss_kib=%d rejected=%d completed=%d failed=%d queue_ms=%v execution_ms=%v first_output_ms=%v first_token_ms=%v tool_ms=%v",
                Connections.Load(),Streams.Load(),Queued.Load(),Executing.Load(),Waiting.Load(),float64(Decisions.Swap(0))/60,Requests.Swap(0),Tokens.Swap(0),PeakRSSKiB.Swap(0),Rejected.Swap(0),Completed.Swap(0),Failed.Swap(0),QueueTime.take(),ExecutionTime.take(),FirstOutput.take(),TokenLatency.take(),ToolTime.take())
        }
    }
}

// A step spans one sandbox, including its independent intent reviews.
type Meter struct{
    Requests,Tokens,Reported atomic.Int64
    start time.Time
    first atomic.Bool
}
type meterKey struct{}
func WithMeter(ctx context.Context,start time.Time)(context.Context,*Meter){
    m:=&Meter{start:start}
    return context.WithValue(ctx,meterKey{},m),m
}
func Request(ctx context.Context){
    Requests.Add(1)
    if m,ok:=ctx.Value(meterKey{}).(*Meter);ok{m.Requests.Add(1)}
}
func FirstToken(ctx context.Context){
    if m,ok:=ctx.Value(meterKey{}).(*Meter);ok&&m.first.CompareAndSwap(false,true){TokenLatency.Observe(time.Since(m.start))}
}
