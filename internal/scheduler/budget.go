package scheduler

import (
    "agenux-cli/internal/consumerstats"
    "time"
)

// Estimates gate dispatch. Reported usage replaces estimates at completion.
// Keep the reservation for requests without a usage report (including errors).
type Budget struct{
    RPM,TPM,RequestsPerStep,TokensPerStep int64
    ModelConcurrency,MemoryMiB,WorkerMiB int
}

func(b Budget)Slots(physical int)int{
    if b.RPM<0||b.TPM<0||b.RequestsPerStep<0||b.TokensPerStep<0||
        b.RPM>0&&(b.RequestsPerStep<1||b.RequestsPerStep>b.RPM)||
        b.TPM>0&&(b.TokensPerStep<1||b.TokensPerStep>b.TPM)||
        b.ModelConcurrency<0||b.MemoryMiB<0||b.WorkerMiB<0||b.MemoryMiB>0&&b.WorkerMiB==0{return 0}
    if b.ModelConcurrency>0{physical=min(physical,b.ModelConcurrency)}
    if b.MemoryMiB>0{physical=min(physical,b.MemoryMiB/b.WorkerMiB)}
    return physical
}

type reservation struct{
    until time.Time
    requests,tokens int64
}
type window struct{
    Budget
    held map[*reservation]bool
    timer *time.Timer
}

func(p *Pool)available(now time.Time)bool{
    w:=&p.window
    if w.RPM==0&&w.TPM==0{return true}
    requests,tokens:=w.RPM,w.TPM
    var next time.Time
    for r:=range w.held{
        if !r.until.IsZero(){
            if !r.until.After(now){delete(w.held,r);continue}
            if next.IsZero()||r.until.Before(next){next=r.until}
        }
        requests-=min(requests,r.requests)
        tokens-=min(tokens,r.tokens)
    }
    if (w.RPM==0||requests>=w.RequestsPerStep)&&(w.TPM==0||tokens>=w.TokensPerStep){return true}
    if w.timer==nil&&!next.IsZero(){
        w.timer=time.AfterFunc(time.Until(next),func(){
            p.mu.Lock();defer p.mu.Unlock()
            w.timer=nil
            p.dispatch()
        })
    }
    return false
}

func(w *window)reserve()*reservation{
    if w.RPM==0&&w.TPM==0{return nil}
    if w.held==nil{w.held=map[*reservation]bool{}}
    r:=&reservation{requests:w.RequestsPerStep,tokens:w.TokensPerStep}
    w.held[r]=true
    return r
}

func(r *reservation)settle(m *consumerstats.Meter){
    if r==nil{return}
    r.until=time.Now().Add(time.Minute)
    if m!=nil&&m.Requests.Load()>0{
        r.requests=m.Requests.Load()
        if m.Reported.Load()==r.requests{r.tokens=m.Tokens.Load()}else{r.tokens=max(r.tokens,m.Tokens.Load())}
    }
}
