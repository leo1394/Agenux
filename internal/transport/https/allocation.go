package consumerhttp

import (
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
)

// Static reservations include draining services. A zero optional node limit
// means that dimension isn't managed here. Never count an unlimited provider
// reservation as zero when a provider budget is in force.
type Allocation struct{
    MaxConcurrent,WarmWorkers int
    MemoryMiB,RPM,TPM int64
}

func(a Allocation)valid()bool{
    return a.MaxConcurrent>0&&a.WarmWorkers>=0&&a.MemoryMiB>=0&&a.RPM>=0&&a.TPM>=0
}

func(c RouterConfig)withinBudget()bool{
    var left Allocation
    if c.NodeBudget!=nil{
        left=*c.NodeBudget
        if !left.valid(){return false}
    }
    for _,s:=range c.Services{
        a:=s.Allocation
        if c.NodeBudget==nil{
            if a!=nil{return false}
            continue
        }
        if a==nil||!a.valid()||a.MaxConcurrent>256||a.WarmWorkers>min(a.MaxConcurrent,32)||
            a.MaxConcurrent>left.MaxConcurrent||a.WarmWorkers>left.WarmWorkers{return false}
        left.MaxConcurrent-=a.MaxConcurrent
        left.WarmWorkers-=a.WarmWorkers
        take:=func(cap,request int64,remaining *int64)bool{
            if cap==0{return true}
            if request==0||request>*remaining{return false}
            *remaining-=request
            return true
        }
        if !take(c.NodeBudget.MemoryMiB,a.MemoryMiB,&left.MemoryMiB)||
            !take(c.NodeBudget.RPM,a.RPM,&left.RPM)||!take(c.NodeBudget.TPM,a.TPM,&left.TPM){return false}
    }
    return true
}

// Pin the actual limits in the private endpoint, not the session identity.
// A budget change requires matching configurations at both ends.
func(a *Allocation)socketKey(binding string)string{
    if a==nil{return binding}
    data,_:=json.Marshal(a)
    sum:=sha256.Sum256(append([]byte(binding),data...))
    return hex.EncodeToString(sum[:])
}
