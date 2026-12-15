package agentruntime

import (
    "context"
    "time"
)

// One timer per supervisor. Losing admission cancels in-flight checks.
type Schedule struct{
    next time.Time
    cancel context.CancelFunc
    done chan struct{}
}

func(s *Schedule)Stop(){
    if s.cancel!=nil{s.cancel();<-s.done;s.cancel=nil}
}

func(s *Schedule)Tick(ctx context.Context,now time.Time,admitted func()bool,check func(context.Context)){
    if ctx.Err()!=nil{return}
    if s.cancel!=nil{
        select{case <-s.done:s.cancel();s.cancel=nil;default:
            if !admitted(){s.cancel()}
            return
        }
    }
    if s.next.IsZero(){s.next=now.Add(time.Minute);return}
    if now.Before(s.next){return}
    if !admitted(){return}
    s.next=now.Add(6*time.Hour)
    work,cancel:=context.WithTimeout(ctx,10*time.Minute)
    done:=make(chan struct{})
    s.done=done;s.cancel=cancel
    go func(){defer close(done);defer cancel();check(work)}()
}

func(s *Schedule)Next()time.Time{return s.next}
func(s *Schedule)Done()<-chan struct{}{return s.done}
func(s *Schedule)Running()bool{return s.cancel!=nil}
