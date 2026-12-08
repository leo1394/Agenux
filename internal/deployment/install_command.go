package deployment

import (
    "context"
    "encoding/json"
    "errors"
    "io"
)

// RunProductionInstall is shared by the formal CLI and standalone installer.
// Neither entry accepts phase commands from an agent or untrusted runtime.
func RunProductionInstall(ctx context.Context,args []string,out io.Writer)error{
    if ctx==nil||out==nil||len(args)!=3||args[1]!="--plan"||(args[0]!="preflight"&&args[0]!="apply"&&args[0]!="recover"&&args[0]!="rollback"){return errors.New("usage: agenux installation preflight|apply|recover|rollback --plan ROOT_OWNED_JSON")}
    plan,err:=ReadProductionPlan(args[2]);if err!=nil{return err}
    journal,err:=OpenInstallJournal(plan.Directory);if err!=nil{return err};defer journal.Close()
    host,err:=OpenProductionHost(plan);if err!=nil{return err};defer host.Close()
    if args[0]=="preflight"{if err=host.Preflight(ctx,host.PlanDigest());err!=nil{return err};return json.NewEncoder(out).Encode(map[string]any{"preflight":"PASS","instance":plan.Instance,"planDigest":host.PlanDigest(),"servicesChanged":false})}
    transaction:=InstallTransaction{Journal:journal,Host:host}
    if args[0]=="rollback"{return transaction.Rollback(ctx,plan.Instance,host.PlanDigest())}
    if args[0]=="recover"{return transaction.Recover(ctx,plan.Instance,host.PlanDigest())}
    return transaction.Apply(ctx,plan.Instance,host.PlanDigest())
}
