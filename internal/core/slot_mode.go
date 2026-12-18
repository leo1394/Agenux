package core

import (
    "agenux-cli/internal/transport/a2x"
    "agenux-cli/internal/execution"
    "context"
    "time"
)

// Deployment policy only. A2X session.open.exclusive controls input ownership
// and has no bearing on physical capacity or admission.
type SlotMode string

const (
    SlotExclusive SlotMode="exclusive"
    SlotMultiplexed SlotMode="multiplexed"
)

func(m SlotMode)valid()bool{return m==""||m==SlotExclusive||m==SlotMultiplexed}

func(c Config)ValidA2XSlots()bool{
    limit:=a2x.MaxConnections
    if c.A2XSlotMode==SlotMultiplexed{limit=execution.MaxNativeExecutions}
    return c.A2XSlotMode.valid()&&c.A2XMaxSlots>=0&&c.A2XMaxSlots<=limit
}

// Exclusive mode keeps the connection reservation through disconnect. In
// multiplexed mode the transport's independent admission bound still applies.
// Delegated views share this same execution capacity and retain grant limits.
func(s *Server)configureA2XSlots(){
    limit:=s.config.A2XMaxSlots
    if s.config.A2XSlotMode!=SlotMultiplexed{
        s.peers.Limit=limit
        return
    }
    if limit==0{limit=execution.MaxNativeExecutions}
    s.nativeSlots=make(chan struct{},limit)
}

// PTY startup and durable task admission run under the registry lock and
// cannot wait there. A running PTY retains capacity even when detached.
func(s *Server)tryNativeSlot()bool{
    if s.nativeSlots==nil{return true}
    select{case s.nativeSlots<-struct{}{}:return true;default:return false}
}

func(s *Server)releaseNativeSlot(){
    if s.nativeSlots!=nil{<-s.nativeSlots}
}

// RPC turns may wait outside the registry lock. Their connection continues
// routing cancellation, and the number of waiting peers is transport-bounded.
func(s *Server)waitNativeSlot(ctx context.Context)error{
    timer:=time.NewTimer(30*time.Second)
    defer timer.Stop()
    select{
    case s.nativeSlots<-struct{}{}:return nil
    case <-ctx.Done():return ctx.Err()
    case <-timer.C:return errBusy
    }
}
