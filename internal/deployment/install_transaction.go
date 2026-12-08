package deployment

import (
    "context"
    "errors"
    "regexp"
    "time"
)

var ErrInstallPending=errors.New("INSTALL_RECOVERY_REQUIRED")
var ErrInstallPlan=errors.New("INVALID_INSTALL_TRANSACTION")
// These phases deliberately separate a consistent stopped snapshot from the
// earlier inventory. No public admission is restored until verification passes.
var installPhases=[]string{"deny-ingress","quiesce","stop-old","seal-snapshot","convert-state","install-files","start-new","verify-new","publish-ingress"}
var planDigest=regexp.MustCompile(`^[0-9a-f]{64}$`)
type InstallState struct{
    Version int `json:"version"`
    PlanDigest string `json:"planDigest"`
    Instance string `json:"instance"`
    Status string `json:"status"`
    Completed int `json:"completed"`
    Pending string `json:"pending,omitempty"`
    RollbackNext int `json:"rollbackNext"`
}
// Journal.Store must atomically replace and fsync the record under an exclusive
// installer lock. A Store error is an uncertain commit; callers must reload,
// never assume the write did not occur. No credentials belong in this record.
type InstallJournal interface{Load()(InstallState,error);Store(InstallState)error}
type InstallHost interface{
    Preflight(context.Context,string)error
    Apply(context.Context,string)error
    DenyIngress(context.Context)error
    // Must stop both writers, prove exact artifact identity, preserve new native
    // data and monotonic MFA counters, or refuse rollback without changing data.
    RollbackSafe(context.Context,InstallState)error
    // Undo is idempotent and compare-and-swap guarded. Pending phases may have
    // committed before their acknowledgement; blindly replacing files is unsafe.
    Undo(context.Context,string)error
}
type InstallTransaction struct{Journal InstallJournal;Host InstallHost}
func validInstallState(s InstallState)bool{
    if s.Version!=1||!planDigest.MatchString(s.PlanDigest)||!instancePattern.MatchString(s.Instance)||s.Completed<0||s.Completed>len(installPhases){return false}
    switch s.Status{case "applying":return s.RollbackNext==-1&&(s.Pending==""||s.Completed<len(installPhases)&&s.Pending==installPhases[s.Completed])
    case "committed":return s.Completed==len(installPhases)&&s.Pending==""&&s.RollbackNext==-1
    case "rolling-back":
        last:=s.Completed-1;if s.Pending!=""{if s.Completed>=len(installPhases)||s.Pending!=installPhases[s.Completed]{return false};last=s.Completed}
        return s.RollbackNext>=-1&&s.RollbackNext<=last
    case "rolled-back":return s.RollbackNext==-1&&s.Pending==""
    };return false
}
// Apply never resumes an interrupted forward install. Recovery must reconcile
// what really changed before any new plan can start. The host is a privileged,
// deployment-owned implementation, never commands or phases from an A2X caller.
func(t InstallTransaction)Apply(ctx context.Context,instance,digest string)error{
    if ctx==nil||t.Journal==nil||t.Host==nil||!instancePattern.MatchString(instance)||!planDigest.MatchString(digest){return ErrInstallPlan}
    previous,err:=t.Journal.Load();if err!=nil{return err}
    if previous.Version!=0{return ErrInstallPending}
    if err=t.Host.Preflight(ctx,digest);err!=nil{return err}
    state:=InstallState{Version:1,Instance:instance,PlanDigest:digest,Status:"applying",RollbackNext:-1}
    if err=t.Journal.Store(state);err!=nil{return err}
    for index,phase:=range installPhases{
        if err=ctx.Err();err!=nil{return err}
        state.Pending=phase
        if err=t.Journal.Store(state);err!=nil{return err}
        if err=t.Host.Apply(ctx,phase);err!=nil{
            // Keep intent durable. Recovery is explicit; it can require an
            // administrator to reconcile post-start data or uncertain health.
            return errors.Join(err,ErrInstallPending)
        }
        state.Completed=index+1;state.Pending=""
        if err=t.Journal.Store(state);err!=nil{return errors.Join(err,ErrInstallPending)}
    }
    state.Status="committed";return t.Journal.Store(state)
}
func(t InstallTransaction)Recover(ctx context.Context,instance,digest string)error{return t.recover(ctx,instance,digest,false)}
// Rollback is explicit administrator intent after a committed cutover. Recover
// retains its refusal to undo a successful installation implicitly.
func(t InstallTransaction)Rollback(ctx context.Context,instance,digest string)error{return t.recover(ctx,instance,digest,true)}
func(t InstallTransaction)recover(ctx context.Context,instance,digest string,committed bool)error{
    if ctx==nil||t.Journal==nil||t.Host==nil{return ErrInstallPlan}
    state,err:=t.Journal.Load();if err!=nil{return err}
    if !validInstallState(state)||state.Instance!=instance||state.PlanDigest!=digest{return ErrInstallPlan}
    if state.Status=="rolled-back"{return nil}
    if state.Status=="committed"&&!committed{return ErrInstallPending}
    // Recovery is bounded independently of the canceled installation caller,
    // but remains cancellable by an explicitly canceled recovery invocation.
    // Recovery can checkpoint and restore sealed native/configuration trees.
    // Service operations keep their own short deadlines; allow the bounded
    // data phases to finish rather than canceling them after sixty seconds.
    bounded,cancel:=context.WithTimeout(ctx,45*time.Minute);defer cancel()
    if err=t.Host.DenyIngress(bounded);err!=nil{return err}
    if err=t.Host.RollbackSafe(bounded,state);err!=nil{return errors.Join(err,ErrInstallPending)}
    if state.Status!="rolling-back"{
        state.Status="rolling-back";state.RollbackNext=state.Completed-1
        if state.Pending!=""{state.RollbackNext=state.Completed}
        if err=t.Journal.Store(state);err!=nil{return err}
    }
    for state.RollbackNext>=0{
        phase:=installPhases[state.RollbackNext]
        if err=t.Host.Undo(bounded,phase);err!=nil{return errors.Join(err,ErrInstallPending)}
        state.RollbackNext--
        if err=t.Journal.Store(state);err!=nil{return errors.Join(err,ErrInstallPending)}
    }
    state.Status="rolled-back";state.Pending="";return t.Journal.Store(state)
}
