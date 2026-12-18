package execution

import (
    "context"
    "os"
    "path/filepath"
    "testing"
    "time"

    "agenux-cli/internal/adapter"
    "agenux-cli/internal/consumerstats"
)

func TestMain(m *testing.M){
    if len(os.Args)==4&&os.Args[1]=="consumer"&&os.Args[2]=="codex-worker"{
        if CodexWorker(os.Args[3])!=nil{os.Exit(1)}
        os.Exit(0)
    }
    os.Exit(m.Run())
}

// Only terminate our own blank children. No CLI is assigned a real input.
func TestBuilderPoolFaults(t *testing.T){
    if os.Getenv("AGENUX_TEST_WARM")!="1"{t.Skip("requires Builder")}
    rt:=TextRuntime{Instance:"codex-main",Model:adapter.AstraBaseline,CodexAuthFile:filepath.Join(t.TempDir(),"auth.json"),WarmWorkers:1}
    if err:=os.WriteFile(rt.CodexAuthFile,[]byte(`{"OPENAI_API_KEY":"synthetic"}`),0600);err!=nil{t.Fatal(err)}
    rt,release,err:=rt.acquire()
    if err!=nil{t.Fatal(err)}
    defer release()
    p:=newWorkerPool(rt)
    defer p.close()
    wait:=func(){
        t.Helper()
        until:=time.Now().Add(6*time.Second)
        for len(p.idle)==0{
            if time.Now().After(until){t.Fatal("no spare")}
            time.Sleep(10*time.Millisecond)
        }
    }
    wait()
    w:=<-p.idle
    w.cancel()
    w.ready.SetReadDeadline(time.Now().Add(3*time.Second))
    var mark [1]byte
    if _,err=w.ready.Read(mark[:]);err==nil{t.Fatal("dead worker replied")}
    p.idle<-w
    if stale:=p.take(rt);stale!=nil{stale.discard();t.Fatal("dead worker assigned")}
    if _,err=os.Stat(w.root);!os.IsNotExist(err){t.Fatal("worker directory retained")}
    wait()
    p.close()
    t.Log("killed idle child rejected, reaped and replenished")
    failed:=consumerstats.WarmFailures.Load()
    wrong:=rt
    wrong.entry=filepath.Join(t.TempDir(),"absent")
    recovery:=newWorkerPool(wrong)
    defer recovery.close()
    for i:=range 3{
        if i!=0{recovery.demand<-wrong}
        until:=time.Now().Add(5*time.Second)
        for consumerstats.WarmFailures.Load()<=failed+int64(i){
            if time.Now().After(until){t.Fatal("missing preparation failure")}
            time.Sleep(time.Millisecond)
        }
    }
    recovery.demand<-rt
    select{
    case spare:=<-recovery.idle:
        consumerstats.WarmIdle.Add(-1)
        defer spare.discard()
        if !spare.valid(rt)||spare.valid(wrong){t.Fatal("revision path mismatch")}
        changed:=rt;changed.Model="gpt-6.4-astra"
        if spare.valid(changed){t.Fatal("model change accepted")}
        spare.born=time.Now().Add(-idleLifetime)
        if spare.valid(rt){t.Fatal("expired spare")}
    case <-time.After(6*time.Second):t.Fatal("no recovery")
    }
    ctx,stop:=context.WithCancel(context.Background());stop()
    if child,err:=prepareWorker(ctx,rt);err==nil{child.discard();t.Fatal("cancelled worker started")}
    t.Log("three failures, successful recovery, version/model fence, expiry and cancellation")
}
