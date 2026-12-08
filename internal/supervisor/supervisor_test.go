package supervisor

import (
    "context"
    "errors"
    "os/exec"
    "sync"
    "testing"
    "time"
)
type testChild struct{done chan struct{};once sync.Once;terminate,kill func()}
func(c *testChild)Done()<-chan struct{}{return c.done}
func(c *testChild)Terminate()error{if c.terminate!=nil{c.terminate()};return nil}
func(c *testChild)Kill()error{if c.kill!=nil{c.kill()};c.once.Do(func(){close(c.done)});return nil}
func testOptions()Options{return Options{time.Second,10*time.Millisecond,time.Hour}}
func TestStartupFailureStopsAlreadyStartedChildren(t *testing.T){
    child:=&testChild{done:make(chan struct{})};killed:=false;child.kill=func(){killed=true}
    published,withdrawn:=false,false
    steps:=[]Step{{"backend",func(context.Context)(Child,error){return child,nil},func(context.Context)error{return nil}},{"ingress",func(context.Context)(Child,error){return nil,errors.New("synthetic failure")},func(context.Context)error{return nil}}}
    err:=Run(context.Background(),steps,Hooks{Publish:func()error{published=true;return nil},Withdraw:func()error{withdrawn=true;return nil}},testOptions())
    if err==nil||published||!withdrawn||!killed{t.Fatal("startup cleanup failed")}
}
func TestChildExitCancelsReadinessAndNeverPublishes(t *testing.T){
    child:=&testChild{done:make(chan struct{})};published:=false
    step:=Step{"backend",func(context.Context)(Child,error){return child,nil},func(ctx context.Context)error{child.once.Do(func(){close(child.done)});<-ctx.Done();return ctx.Err()}}
    err:=Run(context.Background(),[]Step{step},Hooks{Publish:func()error{published=true;return nil},Withdraw:func()error{return nil}},testOptions())
    if err==nil||published{t.Fatal("published exited service")}
}
func TestShutdownWithdrawsBeforeReverseTermination(t *testing.T){
    var events []string;ctx,cancel:=context.WithCancel(context.Background());defer cancel()
    steps:=[]Step{}
    for _,name:=range []string{"backend","ingress"}{name:=name;child:=&testChild{done:make(chan struct{})};child.terminate=func(){events=append(events,name);child.once.Do(func(){close(child.done)})};steps=append(steps,Step{name,func(context.Context)(Child,error){return child,nil},func(context.Context)error{return nil}})}
    err:=Run(ctx,steps,Hooks{Publish:func()error{cancel();return nil},Withdraw:func()error{events=append(events,"withdraw");return nil}},testOptions())
    if err==nil||len(events)!=3||events[0]!="withdraw"||events[1]!="ingress"||events[2]!="backend"{t.Fatal(events,err)}
}

func TestRefreshFailureWithdrawsAndReapsRealChild(t *testing.T){
    command:=exec.Command("/bin/sleep","30")
    step:=Step{"synthetic",func(ctx context.Context)(Child,error){return StartCommand(ctx,command)},func(context.Context)error{return nil}}
    withdrawn:=false
    err:=Run(context.Background(),[]Step{step},Hooks{Publish:func()error{return nil},Withdraw:func()error{withdrawn=true;return nil},Refresh:func(context.Context)error{return errors.New("synthetic access refresh failure")}},testOptions())
    if err==nil||!withdrawn||command.ProcessState==nil{t.Fatal("child was not reaped")}
}
