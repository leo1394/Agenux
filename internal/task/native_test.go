package task

import (
    "context"
    "testing"
    "time"
)

func TestNativeGrantExpiryAndWorkerBoundary(t *testing.T){
    base,_:=testLedger(t)
    profiles:=[]Profile{{Name:"report"},{Name:"super",Native:true}}
    l,err:=NewWithProfiles(base.state,base.instance,profiles);if err!=nil{t.Fatal(err)}
    fixed:=func(context.Context,Input)(Outcome,error){return Outcome{},nil}
    if _,err=NewWorker(l,map[string]Executor{"report":fixed});err!=nil{t.Fatal(err)}
    if _,err=NewWorker(l,map[string]Executor{"report":fixed,"super":fixed});err==nil{t.Fatal("interactive profile accepted as background program")}
    now:=time.Now()
    l.now=func()time.Time{return now}
    g,err:=l.Create(owner,"agent","super",60,1);if err!=nil{t.Fatal(err)}
    if _,err=l.Submit(owner,g.GrantID,g.Credential,g.Profile,"key","fixed");err==nil{t.Fatal("native grant accepted for background execution")}
    restored,err:=NewWithProfiles(base.state,base.instance,profiles);if err!=nil{t.Fatal(err)}
    restored.now=l.now
    bound,err:=restored.BindNative(owner,g.GrantID,g.Credential)
    if err!=nil||restored.CheckNative(bound)!=nil{t.Fatal("lost native grant",err)}
    other:=owner;other.ID="33333333-3333-4333-8333-333333333333"
    if _,err=restored.BindNative(other,g.GrantID,g.Credential);err==nil{t.Fatal("other owner")}
    now=time.UnixMilli(g.ExpiresAt)
    if restored.CheckNative(bound)==nil{t.Fatal("expired binding")}
    if _,err=restored.BindNative(owner,g.GrantID,g.Credential);err==nil{t.Fatal("expired reconnect")}
}

func TestBoundTaskPersistenceScopeAndAttemptFence(t *testing.T){
    base,_:=testLedger(t)
    profiles:=[]Profile{{Name:"super",Native:true},{Name:"report"}}
    l,err:=NewWithProfiles(base.state,base.instance,profiles);if err!=nil{t.Fatal(err)}
    issueNative:=func()NativeGrant{
        grant,e:=l.Create(owner,"supervisor","super",60,1);if e!=nil{t.Fatal(e)}
        g,e:=l.BindNative(owner,grant.GrantID,grant.Credential);if e!=nil{t.Fatal(e)}
        return g
    }
    first,second:=issueNative(),issueNative()
    sid,_:=uuid()
    started,created,err:=l.BeginNative(first,sid,"","req","first",nil,true)
    if err!=nil||!created||started.ContextID!=sid{t.Fatal("submission",err)}
    if _,_,err=l.NativeTask(second,started.ID);err!=ErrUnavailable{t.Fatal("cross-grant read",err)}
    if _,_,err=l.BeginNative(first,sid,"","req","changed",nil,true);err!=ErrConflict{t.Fatal("reused key")}
    if _,_,err=l.BeginNative(first,sid,"","req2","second",nil,true);err!=ErrLimit{t.Fatal("overlap")}
    if next,e:=l.Claim();e!=nil||next.ID!=""{t.Fatal("fixed worker claimed native task")}
    restarted,err:=NewWithProfiles(base.state,base.instance,profiles);if err!=nil{t.Fatal(err)}
    if err=restarted.RecoverInterrupted();err!=nil{t.Fatal(err)}
    saved,created,err:=restarted.BeginNative(first,sid,"","req","first",nil,true)
    if err!=nil||created||saved.ID!=started.ID||saved.State!="failed"||saved.Failure.Code!="WORKER_INTERRUPTED"{t.Fatal("restart replay",err)}
    if err=restarted.Finish(saved.ID,saved.AttemptID,"late","","none");err!=ErrUnavailable{t.Fatal("stale attempt")}
    active,_,err:=restarted.BeginNative(second,sid,"","req","first",nil,true);if err!=nil{t.Fatal(err)}
    if err=restarted.Revoke(owner,second.ID);err!=nil{t.Fatal(err)}
    if _,_,err=restarted.NativeTask(second,active.ID);err!=ErrDenied{t.Fatal("revoked grant")}
    if err=restarted.Finish(active.ID,active.AttemptID,"late","","none");err!=ErrUnavailable{t.Fatal("late publish")}
}

func TestTerminalTaskSourceAndCanceledRun(t *testing.T){
    base,_:=testLedger(t)
    l,err:=NewWithProfiles(base.state,base.instance,[]Profile{{Name:"super",Native:true}});if err!=nil{t.Fatal(err)}
    grant,err:=l.Create(owner,"controller","super",60,1);if err!=nil{t.Fatal(err)}
    g,err:=l.BindNative(owner,grant.GrantID,grant.Credential);if err!=nil{t.Fatal(err)}
    sid,_:=uuid();run,_:=uuid()
    start:=func(key string)Task{
        work,created,e:=l.BeginNative(g,sid,run,key,"inspect",nil,true)
        if e!=nil||!created{t.Fatal("admission",e)}
        return work
    }
    first:=start("one")
    if err=l.Finish(first.ID,first.AttemptID,"done","","unknown");err!=nil{t.Fatal(err)}
    saved,view,err:=l.NativeTask(g,first.ID)
    if err!=nil||view["resultSource"]!="controller"{t.Fatal("task source",err)}
    wire,err:=l.wireTask(document{},saved,nil)
    if err!=nil||wire["metadata"].(map[string]any)["a2x.resultSource"]!="controller"||a2aArtifact(saved)["metadata"].(map[string]string)["a2x.resultSource"]!="controller"{t.Fatal("A2A provenance",err)}
    next:=start("two")
    if _,err=l.A2A(context.Background(),owner,g.ID,grant.Credential,"CancelTask",params(map[string]any{"id":next.ID}));err!=nil{t.Fatal(err)}
    if err=l.Finish(next.ID,next.AttemptID,"late","","unknown");err!=ErrUnavailable{t.Fatal("late result after cancellation",err)}
    if _,_,err=l.BeginNative(g,sid,run,"three","inspect",nil,true);err!=ErrLimit{t.Fatal("reused canceled run",err)}
    run,_=uuid();start("three")
}

func TestNativeTurnCancellationStopsExecutor(t *testing.T){
    base,_:=testLedger(t)
    l,err:=NewWithProfiles(base.state,base.instance,[]Profile{{Name:"super",Native:true}});if err!=nil{t.Fatal(err)}
    grant,err:=l.Create(owner,"controller","super",60,1);if err!=nil{t.Fatal(err)}
    g,err:=l.BindNative(owner,grant.GrantID,grant.Credential);if err!=nil{t.Fatal(err)}
    sid,_:=uuid()
    item,_,err:=l.BeginNative(g,sid,"","turn","inspect",nil,true);if err!=nil{t.Fatal(err)}
    ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second);defer cancel()
    started,done:=make(chan struct{}),make(chan error,1)
    go func(){
        done<-l.RunNative(ctx,g,item.ID,func(ctx context.Context,in Input)(Outcome,error){
            close(started)
            <-ctx.Done()
            return Outcome{Artifact:"late"},nil
        })
    }()
    select{case <-started:case <-ctx.Done():t.Fatal("not started")}
    if _,err=l.A2A(ctx,owner,g.ID,grant.Credential,"CancelTask",params(map[string]any{"id":item.ID}));err!=nil{t.Fatal(err)}
    select{case err=<-done:if err!=nil{t.Fatal(err)};case <-ctx.Done():t.Fatal("executor not canceled")}
    saved,_,err:=l.NativeTask(g,item.ID)
    if err!=nil||saved.State!="canceled"||saved.Artifact!=""{t.Fatal("late result after cancel",err)}
}
