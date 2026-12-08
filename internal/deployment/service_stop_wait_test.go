package deployment

import (
    "context"
    "errors"
    "testing"
    "time"
)

func TestWaitServiceStoppedAfterAcceptedBootout(t *testing.T){
    calls:=0
    err:=waitServiceStopped(context.Background(),func(context.Context)error{calls++;if calls<3{return errors.New("still loaded")};return nil})
    if err!=nil||calls!=3{t.Fatalf("calls=%d err=%v",calls,err)}
}
func TestWaitServiceStoppedHonorsDeadline(t *testing.T){
    ctx,cancel:=context.WithTimeout(context.Background(),10*time.Millisecond);defer cancel()
    err:=waitServiceStopped(ctx,func(context.Context)error{return errors.New("not confirmed")})
    if !errors.Is(err,context.DeadlineExceeded){t.Fatal(err)}
}
func TestWaitServiceStoppedHonorsCancellation(t *testing.T){
    ctx,cancel:=context.WithCancel(context.Background());cancel()
    err:=waitServiceStopped(ctx,func(context.Context)error{t.Fatal("query after cancellation");return nil})
    if !errors.Is(err,context.Canceled){t.Fatal(err)}
}
