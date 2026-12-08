package deployment

import (
    "context"
    "errors"
    "reflect"
    "strings"
    "testing"
    "time"
)
type testInstallJournal struct{state InstallState;fail bool}
func(j *testInstallJournal)Load()(InstallState,error){return j.state,nil}
func(j *testInstallJournal)Store(s InstallState)error{j.state=s;if j.fail{j.fail=false;return errors.New("uncertain sync")};return nil}
type testInstallHost struct{applied,undone []string;fail string;unsafe bool;denied bool}
func(h *testInstallHost)Preflight(context.Context,string)error{return nil}
func(h *testInstallHost)Apply(ctx context.Context,p string)error{h.applied=append(h.applied,p);if p==h.fail{return errors.New("synthetic phase failure")};return nil}
func(h *testInstallHost)DenyIngress(context.Context)error{h.denied=true;return nil}
func(h *testInstallHost)RollbackSafe(context.Context,InstallState)error{if !h.denied||h.unsafe{return errors.New("unreconciled data")};return nil}
func(h *testInstallHost)Undo(ctx context.Context,p string)error{h.undone=append(h.undone,p);return nil}
func TestInstallTransactionCommitAndNoAutomaticReplay(t *testing.T){
    j:=&testInstallJournal{};h:=&testInstallHost{};tx:=InstallTransaction{j,h};digest:=strings.Repeat("a",64)
    if err:=tx.Apply(context.Background(),"default",digest);err!=nil{t.Fatal(err)}
    if !reflect.DeepEqual(h.applied,installPhases)||j.state.Status!="committed"{t.Fatal(h.applied,j.state)}
    if tx.Apply(context.Background(),"default",digest)!=ErrInstallPending||tx.Recover(context.Background(),"default",digest)!=ErrInstallPending{t.Fatal("committed installation replayed")}
}
func TestInstallEveryPhaseFailureReconcilesPendingInReverse(t *testing.T){
    for index,phase:=range installPhases{t.Run(phase,func(t *testing.T){
        j:=&testInstallJournal{};h:=&testInstallHost{fail:phase};tx:=InstallTransaction{j,h};digest:=strings.Repeat("b",64)
        if tx.Apply(context.Background(),"default",digest)==nil||j.state.Pending!=phase{t.Fatal("lost intent")}
        if err:=tx.Recover(context.Background(),"default",digest);err!=nil{t.Fatal(err)}
        expected:=[]string{};for i:=index;i>=0;i--{expected=append(expected,installPhases[i])}
        if !reflect.DeepEqual(h.undone,expected)||j.state.Status!="rolled-back"{t.Fatal(h.undone,j.state)}
    })}
}
func TestInstallRecoveryRefusesUnreconciledNewDataAndWrongPlan(t *testing.T){
    j:=&testInstallJournal{};h:=&testInstallHost{fail:"verify-new",unsafe:true};tx:=InstallTransaction{j,h};digest:=strings.Repeat("c",64)
    tx.Apply(context.Background(),"opencode-main",digest)
    if tx.Recover(context.Background(),"default",digest)!=ErrInstallPlan{t.Fatal("wrong instance")}
    if tx.Recover(context.Background(),"opencode-main",digest)==nil||len(h.undone)!=0||!h.denied{t.Fatal("unsafe rollback")}
    h.unsafe=false;j.fail=true
    if tx.Recover(context.Background(),"opencode-main",digest)==nil{t.Fatal("sync failure hidden")}
    if err:=tx.Recover(context.Background(),"opencode-main",digest);err!=nil{t.Fatal(err)}
    if j.state.Status!="rolled-back"{t.Fatal(j.state)}
}

func TestCommittedRollbackRequiresExplicitIntentAndDataSafety(t *testing.T){
    j:=&testInstallJournal{};h:=&testInstallHost{};tx:=InstallTransaction{j,h};digest:=strings.Repeat("d",64)
    if err:=tx.Apply(context.Background(),"default",digest);err!=nil{t.Fatal(err)}
    if tx.Recover(context.Background(),"default",digest)!=ErrInstallPending{t.Fatal("recovery undid committed cutover")}
    h.unsafe=true;if tx.Rollback(context.Background(),"default",digest)==nil||len(h.undone)!=0||j.state.Status!="committed"{t.Fatal("unverified data rollback")}
    h.unsafe=false;if err:=tx.Rollback(context.Background(),"default",digest);err!=nil{t.Fatal(err)}
    expected:=[]string{};for i:=len(installPhases)-1;i>=0;i--{expected=append(expected,installPhases[i])};if !reflect.DeepEqual(h.undone,expected)||j.state.Status!="rolled-back"{t.Fatal("incomplete committed rollback")}
}

type deadlineInstallHost struct{testInstallHost;remaining time.Duration}
func(h *deadlineInstallHost)DenyIngress(ctx context.Context)error{
    deadline,ok:=ctx.Deadline();if !ok{return errors.New("unbounded recovery")};h.remaining=time.Until(deadline)
    if err:=ctx.Err();err!=nil{return err};h.denied=true;return nil
}
func TestRecoveryDataBudgetHonorsEarlierCallerDeadline(t *testing.T){
    digest:=strings.Repeat("e",64)
    for _,short:=range []bool{false,true}{
        j:=&testInstallJournal{};h:=&deadlineInstallHost{};tx:=InstallTransaction{j,h}
        if err:=tx.Apply(context.Background(),"default",digest);err!=nil{t.Fatal(err)}
        ctx:=context.Background();cancel:=func(){};if short{ctx,cancel=context.WithTimeout(ctx,5*time.Second)}
        if err:=tx.Rollback(ctx,"default",digest);err!=nil{cancel();t.Fatal(err)};cancel()
        if short{if h.remaining>5*time.Second{t.Fatal("caller deadline widened")}}else if h.remaining<44*time.Minute||h.remaining>45*time.Minute{t.Fatal("data budget missing",h.remaining)}
    }
    j:=&testInstallJournal{};h:=&deadlineInstallHost{};tx:=InstallTransaction{j,h};if err:=tx.Apply(context.Background(),"default",digest);err!=nil{t.Fatal(err)}
    ctx,cancel:=context.WithCancel(context.Background());cancel()
    if !errors.Is(tx.Rollback(ctx,"default",digest),context.Canceled)||len(h.undone)!=0{t.Fatal("canceled recovery mutated data")}
}
