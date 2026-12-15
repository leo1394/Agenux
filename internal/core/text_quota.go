package core

import (
    sessions "agenux-cli/internal/session"
    "agenux-cli/internal/store"
    "errors"
    "os"
    "path/filepath"
    "time"
)

// A reservation is charged before execution, including failed attempts. The
// operator sets the upper bound per turn from their provider's enforced limits.
type Limit struct{
    MaxConcurrent int
    DailyTurns int64
    DailyBudgetMicros int64
}

type Limits struct{
    Tenant,App,Owner Limit
    TurnCostMicros int64
}

type usage struct{
    Day string
    Counts map[string]int64
    running map[string]int
}

func(l Limits)validate()error{
    for _,cap:=range []Limit{l.Tenant,l.App,l.Owner}{
        if cap.MaxConcurrent<0 || cap.DailyTurns<0 || cap.DailyBudgetMicros<0 || l.TurnCostMicros<0 ||
            cap.DailyBudgetMicros>0 && l.TurnCostMicros==0{return errors.New("invalid consumer limits")}
    }
    return nil
}

func(g *TextService)loadUsage()error{
    g.used.running=map[string]int{}
    err:=store.ReadJSON(filepath.Join(g.root,"usage.json"),64<<20,&g.used)
    if os.IsNotExist(err){return nil}
    if err!=nil{return err}
    if g.used.Day=="" || g.used.Counts==nil{return errors.New("invalid usage ledger")}
    return nil
}

// Called with g.mu held, after the idempotency check. The root has a single writer.
func(g *TextService)reserve(tenant,app,owner string)(func(),error){
    limits:=g.limits
    if tenant==""||app==""||owner==""{return nil,sessions.ErrNotFound}
    day:=time.Now().UTC().Format("2006-01-02")
    if g.used.Day>day{return nil,sessions.ErrState}
    if g.used.Day!=day{g.used.Day=day;g.used.Counts=map[string]int64{}}
    keys:=map[string]Limit{
        textDigest("tenant",tenant):limits.Tenant,
        textDigest("app",tenant,app):limits.App,
        owner:limits.Owner,
    }
    for key,cap:=range keys{
        count:=g.used.Counts[key]
        if cap.MaxConcurrent>0 && g.used.running[key]>=cap.MaxConcurrent ||
            cap.DailyTurns>0 && count>=cap.DailyTurns ||
            cap.DailyBudgetMicros>0 && count>=cap.DailyBudgetMicros/limits.TurnCostMicros{return nil,sessions.ErrLimit}
    }
    persist:=false
    for key,cap:=range keys{
        if cap.DailyTurns>0 || cap.DailyBudgetMicros>0{g.used.Counts[key]++;persist=true}
    }
    if persist && store.SaveJSON(filepath.Join(g.root,"usage.json"),g.used)!=nil{return nil,sessions.ErrState}
    for key:=range keys{g.used.running[key]++}
    return func(){
        for key:=range keys{
            g.used.running[key]--
            if g.used.running[key]==0{delete(g.used.running,key)}
        }
    },nil
}
