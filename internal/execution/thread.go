package execution

import (
    agentruntime "agenux-cli/internal/runtime"
    "agenux-cli/internal/execution/process"
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "context"
    "encoding/json"
    "os"
    "path/filepath"
    "syscall"
)

// A second, privileged binding prevents a modified or deleted control record
// from selecting a different thread, even within the same project.
type threadBinding struct{Instance,Principal,Session,Project,Profile,NativeID string;Model string `json:"model,omitempty"`}
func threadRecord(instance string,n adapter.Profile,plan adapter.Plan)(threadBinding,error){
    hash,err:=adapter.ProfileFingerprint(n)
    return threadBinding{Instance:instance,Principal:plan.Principal,Session:plan.Session,Project:plan.ProjectID,Profile:hash,NativeID:plan.NativeID},err
}
func(p *IsolatedPolicy) bindThread(ctx context.Context,profile IsolatedProfile,plan adapter.Plan,model *string)(string,error){
    if !identity.ValidPrincipalID(p.instanceID)||!identity.ValidPrincipalID(plan.Principal)||!identity.ValidPrincipalID(plan.Session){return "",ErrIsolation}
    models:=adapter.Lookup(profile.Native.Type).Models()
    r:=p.revisions(profile.Native)
    if err:=r.Init();err!=nil{return "",err}
    dir:=filepath.Join(r.Root,"bindings")
    if err:=agentruntime.PrivateRuntimeDir(dir,0700);err!=nil{return "",err}
    file:=filepath.Join(dir,plan.Principal+"-"+plan.Session)
    record,err:=threadRecord(p.instanceID,profile.Native,plan);if err!=nil{return "",err}
    if plan.NativeID==""{
        var selection *adapter.CodexSelection
        policyFile:=filepath.Join(dir,"model-"+p.instanceID+"-"+plan.Principal)
        if profile.ModelPolicy!=""&&profile.ModelPolicy==models.Policy{
            current,e:=currentModel(models,policyFile);if e!=nil{return "",e}
            selection=&adapter.CodexSelection{Current:current}
        }
        pending,err:=os.OpenFile(file,os.O_WRONLY|os.O_CREATE|os.O_EXCL,0600)
        if err!=nil{return "",adapter.ErrUncertain}
        if pending.Close()!=nil{return "",adapter.ErrUncertain}
        id,err:=process.ThreadProcess(ctx,plan,profile.credential(),false,selection);if err!=nil{return "",err}
        plan.NativeID=id;record.NativeID=id
        if _,err=process.RunThread(ctx,plan,profile.credential());err!=nil{return "",err}
        if selection!=nil{
            record.Model=selection.Selected
            if err=advanceModel(models,policyFile,record.Model);err!=nil{return "",err}
        }
        data,_:=json.Marshal(record)
        if err=agentruntime.AtomicRuntimeFile(file,data);err!=nil{return "",err}
        return id,nil
    }
    data,err:=os.ReadFile(file);var saved threadBinding
    if err!=nil||json.Unmarshal(data,&saved)!=nil||saved.Model!=""&&(models.Valid==nil||!models.Valid(saved.Model)){return "",adapter.ErrBinding}
    record.Model=saved.Model
    if saved!=record||model==nil{return "",adapter.ErrBinding}
    *model=saved.Model
    return process.RunThread(ctx,plan,profile.credential())
}

func currentModel(models adapter.ModelStrategy,path string)(string,error){
    data,err:=os.ReadFile(path)
    if os.IsNotExist(err){return models.Baseline,nil}
    if err!=nil||models.Valid==nil||!models.Valid(string(data)){return "",adapter.ErrBinding}
    return string(data),nil
}
func advanceModel(models adapter.ModelStrategy,path,candidate string)error{
    if models.Valid==nil||!models.Valid(candidate){return adapter.ErrBinding}
    lock,err:=agentruntime.RuntimeLock(path+".lock",syscall.LOCK_EX);if err!=nil{return err};defer lock.Close()
    current,err:=currentModel(models,path);if err!=nil{return err}
    if !models.Newer(candidate,current){return nil}
    return agentruntime.AtomicRuntimeFile(path,[]byte(candidate))
}
