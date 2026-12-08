package task

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/store"
    "errors"
    "encoding/json"
    "os"
    "path/filepath"
    "strings"
    "sync"
    "testing"
    "time"
)
var owner=identity.Principal{ID:"11111111-1111-4111-8111-111111111111",Username:"test"}
func testLedger(t *testing.T)(*Ledger,string){
    t.Helper();home:=t.TempDir();os.Chmod(home,0700);s,err:=store.OpenCandidate(home);if err!=nil{t.Fatal(err)};t.Cleanup(func(){s.Close()})
    l,err:=New(s,"22222222-2222-4222-8222-222222222222",[]string{"report"});if err!=nil{t.Fatal(err)};return l,home
}
func issue(t *testing.T,l *Ledger)Issued{t.Helper();g,err:=l.Create(owner,"worker","report",60,1);if err!=nil{t.Fatal(err)};return g}
func submit(t *testing.T,l *Ledger,g Issued,key string)Task{t.Helper();v,err:=l.Submit(owner,g.GrantID,g.Credential,"report",key,"fixed input");if err!=nil{t.Fatal(err)};return v}
func TestGrantScopeIdempotencyAndSecret(t *testing.T){
    l,home:=testLedger(t);g:=issue(t,l);a:=submit(t,l,g,"one");b:=submit(t,l,g,"one");if a.ID!=b.ID{t.Fatal("duplicate task")}
    if _,err:=l.Submit(owner,g.GrantID,g.Credential,"report","one","changed");!errors.Is(err,ErrConflict){t.Fatal(err)}
    other:=identity.Principal{ID:"33333333-3333-4333-8333-333333333333",Username:"other"}
    if _,err:=l.Submit(other,g.GrantID,g.Credential,"report","two","input");err!=ErrDenied{t.Fatal(err)}
    if _,err:=l.Get(other,a.ID);err!=ErrUnavailable{t.Fatal(err)}
    data,err:=os.ReadFile(filepath.Join(home,"go-tasks.json"));if err!=nil{t.Fatal(err)};if strings.Contains(string(data),g.Credential){t.Fatal("credential persisted")}
}
func TestAtomicClaimAndRevocation(t *testing.T){
    l,_:=testLedger(t);g:=issue(t,l);first:=submit(t,l,g,"one");second:=submit(t,l,g,"two")
    var wg sync.WaitGroup;claims:=make(chan Task,16);errs:=make(chan error,16)
    for i:=0;i<16;i++{wg.Add(1);go func(){defer wg.Done();v,err:=l.Claim();claims<-v;errs<-err}()};wg.Wait();close(claims);close(errs)
    for err:=range errs{if err!=nil{t.Fatal(err)}};var active Task;count:=0;for v:=range claims{if v.ID!=""{active=v;count++}};if count!=1||active.ID!=first.ID{t.Fatal("slot or ordering violated",count)}
    if err:=l.Revoke(owner,g.GrantID);err!=nil{t.Fatal(err)}
    if err:=l.Finish(active.ID,active.AttemptID,"late result","","none");err!=ErrUnavailable{t.Fatal("late result accepted",err)}
    for _,id:=range []string{first.ID,second.ID}{v,err:=l.Get(owner,id);if err!=nil||v.State!="canceled"||v.Artifact!=""{t.Fatal(v.State,err)}}
}
func TestCrashNeverRetriesAndAttemptFence(t *testing.T){
    l,_:=testLedger(t);g:=issue(t,l);submit(t,l,g,"one");active,err:=l.Claim();if err!=nil{t.Fatal(err)}
    if err=l.Finish(active.ID,"wrong","result","","none");err!=ErrUnavailable{t.Fatal(err)}
    if err=l.RecoverInterrupted();err!=nil{t.Fatal(err)}
    v,err:=l.Get(owner,active.ID);if err!=nil||v.State!="failed"||v.Failure.Code!="WORKER_INTERRUPTED"||v.Failure.Retryable{t.Fatal(v,err)}
    next,err:=l.Claim();if err!=nil||next.ID!=""{t.Fatal("interrupted work retried",err)}
}
func TestExpiryFencesCompletion(t *testing.T){
    l,_:=testLedger(t);now:=time.Now();l.now=func()time.Time{return now};g:=issue(t,l);submit(t,l,g,"one");active,err:=l.Claim();if err!=nil{t.Fatal(err)}
    now=now.Add(time.Minute);if err=l.Finish(active.ID,active.AttemptID,"late","","none");err!=nil{t.Fatal(err)}
    v,err:=l.Get(owner,active.ID);if err!=nil||v.State!="canceled"||v.Failure.Code!="GRANT_EXPIRED"||v.Artifact!=""{t.Fatal(v,err)}
}
func TestDelegatedReadsAndCancellation(t *testing.T){
    l,_:=testLedger(t);a:=issue(t,l);b:=issue(t,l);v:=submit(t,l,a,"one")
    if _,err:=l.DelegatedGet(owner,b.GrantID,b.Credential,v.ID);err!=ErrUnavailable{t.Fatal("grant escaped",err)}
    events,err:=l.DelegatedEvents(owner,a.GrantID,a.Credential,v.ID,0,100);if err!=nil||len(events)!=1{t.Fatal(err)}
    active,err:=l.Claim();if err!=nil{t.Fatal(err)};if err=l.Cancel(owner,v.ID);err!=nil{t.Fatal(err)}
    live,err:=l.AttemptActive(v.ID,active.AttemptID);if err!=nil||live{t.Fatal("canceled attempt live",err)}
    if err=l.Revoke(owner,a.GrantID);err!=nil{t.Fatal(err)}
    if _,err=l.DelegatedGet(owner,a.GrantID,a.Credential,v.ID);err!=ErrDenied{t.Fatal("revoked read allowed",err)}
}
func TestCorruptLedgerRefused(t *testing.T){
    for _,mutation:=range []string{"unknown-field","duplicate-key","invalid-transition","forged-attempt"}{t.Run(mutation,func(t *testing.T){
        l,home:=testLedger(t);g:=issue(t,l);submit(t,l,g,"one")
        path:=filepath.Join(home,"go-tasks.json");data,err:=os.ReadFile(path);if err!=nil{t.Fatal(err)}
        var d document;if err=json.Unmarshal(data,&d);err!=nil{t.Fatal(err)}
        switch mutation{
        case "unknown-field":data=append([]byte(`{"Unknown":true,`),data[1:]...)
        case "duplicate-key":duplicate:=d.Tasks[0];duplicate.ID="44444444-4444-4444-8444-444444444444";duplicate.Events=append([]Event{},duplicate.Events...);d.NextSeq++;duplicate.Events[0].Seq=d.NextSeq;d.Tasks=append(d.Tasks,duplicate);data,_=json.Marshal(d)
        case "invalid-transition":d.Tasks[0].State="completed";d.Tasks[0].Events[0].State="completed";data,_=json.Marshal(d)
        case "forged-attempt":d.Tasks[0].AttemptID="44444444-4444-4444-8444-444444444444";data,_=json.Marshal(d)
        }
        if err=os.WriteFile(path,data,0600);err!=nil{t.Fatal(err)}
        if _,err=l.Get(owner,d.Tasks[0].ID);err!=ErrState{t.Fatal("invalid state accepted",err)}
    })}
}
func TestDispatchBindingCannotChangeOnRetry(t *testing.T){
    l,_:=testLedger(t);g:=issue(t,l)
    raw:=json.RawMessage(`{"dispatchId":"d","workPackageId":"w","nodeRevision":1,"estimatedMinutes":{"max":4,"min":2},"estimateBasis":"synthetic"}`)
    first,err:=l.SubmitWithDispatch(owner,g.GrantID,g.Credential,"report","one","input",raw);if err!=nil{t.Fatal(err)}
    repeated,err:=l.Submit(owner,g.GrantID,g.Credential,"report","one","input");if err!=nil||repeated.ID!=first.ID||repeated.Dispatch==nil{t.Fatal(err)}
    changed:=json.RawMessage(strings.Replace(string(raw),`"nodeRevision":1`,`"nodeRevision":2`,1))
    if _,err=l.SubmitWithDispatch(owner,g.GrantID,g.Credential,"report","one","input",changed);err!=ErrConflict{t.Fatal(err)}
    for _,bad:=range []string{`null`,`{}`,strings.Replace(string(raw),`"min":2`,`"min":5`,1),strings.Replace(string(raw),`"synthetic"`,`""`,1)}{if _,err=ParseDispatch(json.RawMessage(bad));err==nil{t.Fatal("invalid context accepted")}}
}
func TestUsageReplacesAndFencesLateUpdates(t *testing.T){
    l,_:=testLedger(t);g:=issue(t,l);v:=submit(t,l,g,"one");active,err:=l.Claim();if err!=nil{t.Fatal(err)}
    for _,usage:=range []string{`{"tokens":3}`,`{"tokens":5}`} {if err=l.RecordUsage(v.ID,active.AttemptID,json.RawMessage(usage));err!=nil{t.Fatal(err)}}
    current,err:=l.Get(owner,v.ID);if err!=nil||string(current.Usage)!=`{"tokens":5}`||len(current.Events)!=4{t.Fatal("replacement lost",err)}
    if err=l.Finish(v.ID,active.AttemptID,"complete","","none");err!=nil{t.Fatal(err)}
    if err=l.RecordUsage(v.ID,active.AttemptID,json.RawMessage(`{"tokens":99}`));err!=ErrUnavailable{t.Fatal("late usage accepted",err)}
    if err=l.RecordUsage(v.ID,active.AttemptID,json.RawMessage(`null`));err!=ErrRequest{t.Fatal(err)}
}
func TestProviderAuthWaitIsNotRetried(t *testing.T){
    l,_:=testLedger(t);g:=issue(t,l);v:=submit(t,l,g,"one");active,err:=l.Claim();if err!=nil{t.Fatal(err)}
    if err=l.Finish(v.ID,active.AttemptID,"","PROVIDER_AUTH_REQUIRED","none");err!=nil{t.Fatal(err)}
    current,err:=l.Get(owner,v.ID);if err!=nil||current.State!="auth"{t.Fatal(current.State,err)}
    next,err:=l.Claim();if err!=nil||next.ID!=""{t.Fatal("auth work retried",err)}
    if err=l.Revoke(owner,g.GrantID);err!=nil{t.Fatal(err)}
    current,err=l.Get(owner,v.ID);if err!=nil||current.State!="canceled"{t.Fatal(current.State,err)}
}
