package execution

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "context"
)

// NewIsolatedPiLauncher wires the fixed broker and a fresh authenticated plugin
// channel. Profiles, execution UID and callback are deployment-owned values.
// No public RPC can provide these parameters or choose a new executable.
func NewIsolatedPiLauncher(native *adapter.Native,socket,runRoot string,executionUID uint32,dispatch ToolDispatch)(func(context.Context,identity.Principal,string,int,int,string)(*Managed,error),error){
    if native==nil||socket==""||runRoot==""||executionUID==0{return nil,ErrIsolation}
    return func(ctx context.Context,owner identity.Principal,sid string,cols,rows int,catalog string)(*Managed,error){
        if ctx==nil||!identity.ValidPrincipalID(owner.ID)||!identity.ValidPrincipalID(sid){return nil,ErrIsolation}
        names,err:=catalogNames(catalog);if err!=nil{return nil,err}
        plan,err:=native.Plan(ctx,owner,sid);if err!=nil{return nil,err}
        channel,err:=prepareRunChannel(runRoot,executionUID,names,dispatch);if err!=nil{return nil,err}
        child,err:=DialIsolated(ctx,socket,BrokerRequest{Delegation:nativeRoute(ctx),Version:1,Principal:owner.ID,Session:sid,Plan:plan,Cols:cols,Rows:rows,Run:&RunSpec{Socket:channel.SocketPath(),Token:channel.Token(),Catalog:catalog}})
        if err!=nil{channel.Close();return nil,err}
        rollback:=func(){child.Stop();child.Wait();child.Close();channel.Close()}
        if err=ctx.Err();err!=nil{rollback();return nil,err}
        job,err:=Manage(child,catalog);if err!=nil{rollback();return nil,err}
        if err=channel.bind(job);err!=nil{rollback();return nil,err}
        return job,nil
    },nil
}
