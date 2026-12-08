// Package supervisor owns ordered startup and exact-child shutdown.
package supervisor

import (
    "context"
    "errors"
    "sync"
    "time"
)

var ErrChildExit=errors.New("supervised child exited")
type Child interface{Done()<-chan struct{};Terminate()error;Kill()error}
type Step struct{Name string;Start func(context.Context)(Child,error);Ready func(context.Context)error}
type Hooks struct{Publish func()error;Withdraw func()error;Refresh func(context.Context)error}
type Options struct{ReadyTimeout,StopTimeout,RefreshInterval time.Duration}

// Run never restarts a child in place. The OS service manager owns restart policy.
// Every successful Start must return a child whose Done closes only after Wait.
func Run(ctx context.Context,steps []Step,hooks Hooks,options Options)(result error){
    if len(steps)==0||len(steps)>8||options.ReadyTimeout<=0||options.StopTimeout<=0||options.RefreshInterval<=0||hooks.Publish==nil||hooks.Withdraw==nil{return errors.New("invalid supervisor configuration")}
    names:=map[string]bool{}
    for _,step:=range steps{if step.Name==""||names[step.Name]||step.Start==nil||step.Ready==nil{return errors.New("invalid supervisor step")};names[step.Name]=true}
    work,cancel:=context.WithCancel(ctx);defer cancel()
    var children []Child;var watchers sync.WaitGroup
    exited:=make(chan struct{},1)
    defer func(){
        cancel()
        if err:=hooks.Withdraw();err!=nil{result=errors.Join(result,err)}
        for i:=len(children)-1;i>=0;i--{select{case <-children[i].Done():default:_=children[i].Terminate()}}
        deadline:=time.NewTimer(options.StopTimeout);defer deadline.Stop()
        expired:=false
        for i:=len(children)-1;i>=0;i--{
            if !expired{select{case <-children[i].Done():continue;case <-deadline.C:expired=true}}
            select{case <-children[i].Done():default:_=children[i].Kill()}
        }
        // Wait/reap even after KILL; do not report shutdown while a child is alive.
        for _,child:=range children{<-child.Done()};watchers.Wait()
    }()
    for _,step:=range steps{
        if work.Err()!=nil{if ctx.Err()!=nil{return ctx.Err()};return ErrChildExit}
        child,err:=step.Start(work);if err!=nil{return err};if child==nil||child.Done()==nil{return errors.New("invalid supervised child")};children=append(children,child)
        watchers.Add(1);go func(child Child){defer watchers.Done();select{case <-child.Done():select{case exited<-struct{}{}:default:};cancel();case <-work.Done():}}(child)
        ready,stop:=context.WithTimeout(work,options.ReadyTimeout);err=step.Ready(ready);stop()
        if err!=nil{return err};if work.Err()!=nil{if ctx.Err()!=nil{return ctx.Err()};return ErrChildExit}
    }
    if hooks.Refresh!=nil{if err:=hooks.Refresh(work);err!=nil{return err}}
    if work.Err()!=nil{return ErrChildExit};if err:=hooks.Publish();err!=nil{return err}
    ticker:=time.NewTicker(options.RefreshInterval);defer ticker.Stop()
    for{select{
    case <-ctx.Done():return ctx.Err()
    case <-exited:return ErrChildExit
    case <-ticker.C:if hooks.Refresh!=nil{if err:=hooks.Refresh(work);err!=nil{return err}}
    }}
}
