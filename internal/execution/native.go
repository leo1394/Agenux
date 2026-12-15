//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "context"
    "os/exec"
)

// PlanStarter is supplied by the deployment execution backend, not by RPC.
// It owns identity selection, directory provisioning and executable validation.
// Failure must leave no started child; success transfers that handle to Managed.
type PlanStarter func(context.Context,identity.Principal,string,adapter.Plan,int,int)(ProcessPTY,error)
type NativeLauncher struct{native *adapter.Native;start PlanStarter}
func NewNativeLauncher(native *adapter.Native,start PlanStarter)(*NativeLauncher,error){
    if native==nil||start==nil{return nil,ErrPlan};return &NativeLauncher{native,start},nil
}
func (l *NativeLauncher) Start(ctx context.Context,owner identity.Principal,sid string,cols,rows int,catalog string)(*Managed,error){
    if ctx==nil||cols<1||cols>4096||rows<1||rows>4096{return nil,ErrPlan}
    plan,err:=l.native.Plan(ctx,owner,sid);if err!=nil{return nil,err}
    child,err:=l.start(ctx,owner,sid,plan,cols,rows);if err!=nil{return nil,err}
    if child==nil{return nil,ErrPlan}
    rollback:=func(){child.Stop();child.Wait()}
    if err=ctx.Err();err!=nil{rollback();return nil,err}
    managed,err:=Manage(child,catalog);if err!=nil{rollback();return nil,err}
    return managed,nil
}
// StartLocalNativePlan is an explicit development-only backend. It requires a
// preprovisioned directory and never inherits the controller's environment.
// It provides no UID isolation and is not selected by OpenCandidate or CLI.
func StartLocalNativePlan(ctx context.Context,owner identity.Principal,sid string,plan adapter.Plan,cols,rows int)(ProcessPTY,error){
    if ctx==nil{return nil,ErrPlan};if err:=ctx.Err();err!=nil{return nil,err}
    command:=exec.Command(plan.Executable,plan.Args...);command.Dir=plan.Directory;command.Env=append([]string{},plan.Environment...)
    if plan.Environment==nil{return nil,ErrPlan}
    return StartLocalPTY(command,cols,rows)
}

// IsolatedStarter captures only a deployment-owned broker endpoint. Identity and
// session come from the authenticated core, not native plan path parsing.
func IsolatedStarter(socket string)PlanStarter{
    return func(ctx context.Context,owner identity.Principal,sid string,plan adapter.Plan,cols,rows int)(ProcessPTY,error){
        if !identity.ValidPrincipalID(owner.ID)||!identity.ValidPrincipalID(sid){return nil,ErrIsolation}
        return DialIsolated(ctx,socket,BrokerRequest{Delegation:nativeRoute(ctx),Version:1,Principal:owner.ID,Session:sid,Plan:plan,Cols:cols,Rows:rows})
    }
}
