package task

import (
    "context"
    "errors"
    "encoding/json"
    "sync"
    "time"
)

// Executors are installed from fixed deployment profiles, never task params.
// An executor must stop and reap its execution when ctx is canceled. The worker
// waits for that acknowledgement before releasing its local concurrency slot.
type Input struct{TaskID,AttemptID,Principal,Text string;Dispatch *Dispatch;ObserveUsage func(json.RawMessage)error;Attachments []map[string]json.RawMessage;MessageID string}
type Outcome struct{Artifact,Failure,SideEffect,Model string;Parts json.RawMessage;ReplyMode string}
type Executor func(context.Context,Input)(Outcome,error)
type Worker struct{ledger *Ledger;executors map[string]Executor;mu sync.Mutex;started,recovered bool;interval time.Duration}
func NewWorker(ledger *Ledger,executors map[string]Executor)(*Worker,error){
    if ledger==nil{return nil,ErrState}
    for name:=range ledger.profiles{
        if ledger.native[name] && executors[name]!=nil || !ledger.native[name] && executors[name]==nil{return nil,ErrState}
    }
    copied:=map[string]Executor{};for profile,run:=range executors{if !ledger.profiles[profile]||run==nil{return nil,ErrState};copied[profile]=run}
    return &Worker{ledger:ledger,executors:copied,interval:250*time.Millisecond},nil
}
// NewRecoveredWorker is used when startup already fenced interrupted attempts
// before admitting native sessions. Never recover again after admission.
func NewRecoveredWorker(l *Ledger,executors map[string]Executor)(*Worker,error){
    w,err:=NewWorker(l,executors);if err==nil{w.recovered=true};return w,err
}
func (w *Worker) execute(ctx context.Context,t Task)error{
    return w.ledger.execute(ctx,t,w.executors[t.Profile],w.interval)
}

// RunNative uses the same cancellation, usage and attempt fence as a queued
// task. The executable is selected by the bound session, never by its input.
func(l *Ledger)RunNative(ctx context.Context,g NativeGrant,id string,run Executor)error{
    t,_,err:=l.NativeTask(g,id);if err!=nil{return err}
    if t.NativeRun!=""||t.State!="working"||run==nil{return ErrDenied}
    return l.execute(ctx,t,run,250*time.Millisecond)
}

func(l *Ledger)execute(ctx context.Context,t Task,run Executor,interval time.Duration)error{
    runCtx,cancel:=context.WithCancel(ctx);defer cancel()
    type completed struct{out Outcome;err error};result:=make(chan completed,1)
    go func(){out,err:=run(runCtx,Input{t.ID,t.AttemptID,t.Principal,t.Text,t.Dispatch,func(raw json.RawMessage)error{return l.RecordUsage(t.ID,t.AttemptID,raw)},taskAttachments(t),lastMessageID(t)});result<-completed{out,err}}()
    ticker:=time.NewTicker(interval);defer ticker.Stop()
    interrupted:=false;var checkErr error
    for{
        select{
        case done:=<-result:
            if checkErr!=nil{return checkErr}
            if interrupted||ctx.Err()!=nil{err:=l.Finish(t.ID,t.AttemptID,"","WORKER_INTERRUPTED","unknown");if errors.Is(err,ErrUnavailable){return nil};return err}
            out:=done.out;if out.SideEffect!="none"&&out.SideEffect!="unknown"{out.SideEffect="unknown"}
            if done.err!=nil&&out.Failure==""{out.Failure="UNKNOWN";out.Artifact=""}
            err:=l.finishWithModel(t.ID,t.AttemptID,out.Artifact,out.Parts,out.ReplyMode,out.Failure,out.SideEffect,out.Model)
            if errors.Is(err,ErrUnavailable){return nil};return err
        case <-ctx.Done():
            interrupted=true;cancel()
            // Disable the repeatedly ready parent signal, but continue waiting
            // for the executor acknowledgement and checking grant revocation.
            ctx=context.WithoutCancel(ctx)
        case <-ticker.C:
            active,err:=l.AttemptActive(t.ID,t.AttemptID)
            if err!=nil{checkErr=err;cancel()}else if !active{cancel()}
        }
    }
}
// Run is single-use. Crash recovery happens before workers exist, so live work
// cannot accidentally be marked interrupted by another Run on this worker.
func (w *Worker) Run(ctx context.Context)error{
    if ctx==nil{return ErrRequest};w.mu.Lock();if w.started{w.mu.Unlock();return ErrState};w.started=true;w.mu.Unlock()
    if !w.recovered{if err:=w.ledger.RecoverInterrupted();err!=nil{return err}}
    runCtx,cancel:=context.WithCancel(ctx);defer cancel()
    results:=make(chan error,8);active:=0;var first error
    ticker:=time.NewTicker(w.interval);defer ticker.Stop()
    for{
        if runCtx.Err()!=nil{
            for active>0{if err:=<-results;err!=nil&&first==nil{first=err};active--};return first
        }
        if active<8{
            next,err:=w.ledger.Claim();if err!=nil{first=err;cancel();continue}
            if next.ID!=""{active++;go func(t Task){results<-w.execute(runCtx,t)}(next);continue}
        }
        select{case <-runCtx.Done():case err:=<-results:active--;if err!=nil{first=err;cancel()};case <-ticker.C:}
    }
}

func lastMessageID(t Task)string{if len(t.Messages)==0{return ""};return t.Messages[len(t.Messages)-1].MessageID}
