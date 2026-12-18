package scheduler

import (
    "agenux-cli/internal/consumerstats"
    "context"
    "testing"
    "time"
)

func ticket(tenant,app,owner string,cost int)*request{
    return &request{Class:Class{Keys:[3]string{tenant,app,owner},Cost:cost},since:time.Now(),ready:make(chan struct{})}
}

func TestHierarchicalFairness(t *testing.T){
    for depth:=range 3{
        p:=New(1,Budget{})
        for range 100{p.tree.add(ticket("large","app","owner",1),0)}
        small:=ticket("large","app","owner",2)
        small.Keys[depth]="small"
        p.tree.add(small,0)
        for range 4{
            p.dispatch()
            p.free++
        }
        select{case <-small.ready:default:t.Fatalf("starved at level %d",depth)}
    }
}

func TestResumeBurstAndAge(t *testing.T){
    p:=New(3,Budget{})
    fresh:=ticket("a","b","c",1)
    p.tree.add(fresh,0)
    for range 10{
        r:=ticket("a","b","c",1);r.resume=true
        p.tree.add(r,0)
    }
    p.dispatch()
    select{case <-fresh.ready:default:t.Fatal("resume starvation")}
    old:=ticket("a","b","c",8)
    old.since=time.Now().Add(-time.Minute)
    p.tree.add(old,0)
    p.free++
    p.dispatch()
    select{case <-old.ready:default:t.Fatal("aging")}
}

func TestBudgetAndCancellation(t *testing.T){
    b:=Budget{RPM:3,RequestsPerStep:1,TPM:100,TokensPerStep:10,MemoryMiB:900,WorkerMiB:400,ModelConcurrency:3}
    p:=New(8,b)
    if p.free!=2{t.Fatal("physical cap")}
    c:=ticket("a","b","c",1).Class
    c.Concurrent[2]=1
    meter:=&consumerstats.Meter{}
    release,err:=p.Acquire(context.Background(),c,false,meter);if err!=nil{t.Fatal(err)}
    ctx,cancel:=context.WithCancel(context.Background());cancel()
    if _,err=p.Acquire(ctx,c,false,nil);err!=context.Canceled{t.Fatal(err)}
    meter.Requests.Add(2);meter.Reported.Add(2);meter.Tokens.Add(99)
    release();release()
    if p.free!=2||len(p.tree.order)!=0||len(p.active)!=0{t.Fatal("leaked reservations")}
    if p.available(time.Now()){t.Fatal("ignored actual usage")}
    p.window.timer.Stop()
    if !p.available(time.Now().Add(61*time.Second)){t.Fatal("rate window stuck")}
}

func TestExpensiveBacklogDoesNotStall(t *testing.T){
    p:=New(1,Budget{})
    one,two:=ticket("a","b","c",8),ticket("a","b","c",8)
    p.tree.add(one,0);p.tree.add(two,0)
    p.dispatch()
    p.free++
    p.dispatch()
    select{case <-two.ready:default:t.Fatal("stacked deficits stalled an idle slot")}
}

func TestTenantWeights(t *testing.T){
    p:=New(12,Budget{})
    for range 20{
        r:=ticket("priority","one","alice",1)
        r.TenantWeight=3
        p.tree.add(r,0)
        p.tree.add(ticket("standard","two","bob",1),0)
    }
    p.dispatch()
    if p.active["priority"]!=9||p.active["standard"]!=3{t.Fatal(p.active)}
}

func TestExclusiveTurnReservation(t *testing.T){
    p:=New(2,Budget{RPM:2,RequestsPerStep:1})
    c:=ticket("a","app","one",1).Class
    c.Concurrent[2]=1
    other:=c;other.Keys[2]="two"
    release:=p.ReserveTurn(c)
    if release==nil||p.ReserveTurn(c)!=nil{t.Fatal("owner ceiling")}
    rollback:=p.ReserveTurn(other)
    if rollback==nil{t.Fatal("unrelated owner blocked")}
    rollback(nil);rollback(nil)
    if p.free!=1||len(p.window.held)!=1{t.Fatal("unused turn charged")}
    finish:=p.ReserveTurn(other)
    if finish==nil{t.Fatal("reservation leaked")}
    release(&consumerstats.Meter{});finish(&consumerstats.Meter{})
    if p.free!=2||len(p.active)!=0||p.ReserveTurn(c)!=nil{t.Fatal("lost minute budget")}
    p.window.timer.Stop()
}
