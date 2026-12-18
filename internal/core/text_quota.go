package core

import "errors"

// A reservation is charged before execution, including failed attempts. The
// operator sets the upper bound per turn from their provider's enforced limits.
type Limit struct{
    MaxConcurrent int
    MaxPending int
    MaxPendingBytes int
    DailyTurns int64
    DailyBudgetMicros int64
}

type Limits struct{
    Tenant,App,Owner Limit
    HTTPSSlotMode SlotMode `json:",omitempty"`
    Scheduler *Schedule
    TurnCostMicros int64
}

func(l Limits)levels()[3]Limit{return [3]Limit{l.Tenant,l.App,l.Owner}}

func(l Limits)validate()error{
    if !l.HTTPSSlotMode.valid(){return ErrConfig}
    if s:=l.Scheduler;s!=nil&&(s.MaxPending<1||s.MaxPending>100000||s.MaxPendingBytes<1||s.QueueSeconds<1||s.QueueSeconds>180){return ErrConfig}
    if s:=l.Scheduler;s!=nil{
        for tenant,w:=range s.TenantWeights{if tenant==""||w<1||w>8{return ErrConfig}}
    }
    for _,cap:=range l.levels(){
        if cap.MaxPendingBytes<0||cap.MaxPending<0||cap.MaxConcurrent<0 || cap.DailyTurns<0 || cap.DailyBudgetMicros<0 || l.TurnCostMicros<0 ||
            cap.DailyBudgetMicros>0 && l.TurnCostMicros==0{return errors.New("invalid consumer limits")}
    }
    return nil
}
