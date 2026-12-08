package deployment

import (
    "agenux-cli/internal/identity"
    "bytes"
    "context"
    "errors"
    "strings"
    "testing"
)
const oldPrincipal="00000000-0000-4000-8000-000000000001"
const newPrincipal="00000000-0000-4000-8000-000000000002"
func accessFixture()(AccessState,[]Account){return AccessState{oldPrincipal,[]identity.Principal{{UID:501,Username:"alice",ID:oldPrincipal}}},[]Account{{501,"alice","os-alice"},{502,"bob","os-bob"}}}
func TestAccessRetainsOwnershipAndPinsNewAccounts(t *testing.T){
    state,accounts:=accessFixture();pins:=map[string]string{"alice":"os-alice"}
    plan,err:=PlanAccess(state,pins,accounts,[]string{"bob","alice"},[]string{"bob"},func()(string,error){return newPrincipal,nil})
    if err!=nil||len(plan.Allowed)!=1||plan.Allowed[0].Name!="bob"||len(plan.State.Principals)!=2||plan.State.Principals[0].ID!=oldPrincipal{t.Fatal(plan,err)}
    if len(state.Principals)!=1||len(pins)!=1||plan.Identities["bob"]!="os-bob"{t.Fatal("input mutated or identity missing")}
    empty,err:=PlanAccess(state,pins,accounts,[]string{"alice"},[]string{},func()(string,error){t.Fatal("unexpected allocation");return "",nil})
    if err!=nil||len(empty.Allowed)!=0||len(empty.State.Principals)!=1{t.Fatal(empty,err)}
}
func TestAccessRejectsRecreatedAccountBeforeMutation(t *testing.T){
    state,accounts:=accessFixture()
    _,err:=PlanAccess(state,map[string]string{"alice":"different-os-id"},accounts,[]string{"alice"},nil,func()(string,error){return newPrincipal,nil})
    if err==nil{t.Fatal("recreated account accepted")}
    accounts[0].Name="replacement"
    if _,err=PlanAccess(state,nil,accounts,nil,nil,func()(string,error){return newPrincipal,nil});err==nil{t.Fatal("reused UID accepted")}
}
func TestAccessFailureClosesAdmission(t *testing.T){
    var order []string
    err:=SyncAccess(AccessPlan{},func()error{order=append(order,"deny");return nil},func(AccessPlan)error{order=append(order,"persist");return nil},func([]Account)error{order=append(order,"partial-allow");return errors.New("synthetic ACL failure")})
    if err==nil||strings.Join(order,",")!="deny,persist,partial-allow,deny"{t.Fatal(order,err)}
}
func TestSSHConfigPreservesOtherInstancesAndRejectsMalformedBlocks(t *testing.T){
    old:=[]byte("# untouched\nMatch User alice\n    X11Forwarding no\n")
    a,err:=SSHConfig(old,"pi-test","/usr/local/bin/agenux","/run/pi/service.sock",true);if err!=nil{t.Fatal(err)}
    b,err:=SSHConfig(a,"opencode-main","/usr/local/bin/agenux","/run/oc/service.sock",true);if err!=nil{t.Fatal(err)}
    back,err:=SSHConfig(b,"opencode-main","","",false);if err!=nil||!bytes.Equal(back,a){t.Fatal("changed other instance")}
    same,err:=SSHConfig(b,"opencode-main","/usr/local/bin/agenux","/run/oc/service.sock",true);if err!=nil||!bytes.Equal(same,b){t.Fatal("not idempotent")}
    for _,text:=range []string{"# END AGENUX SUBSYSTEM\n","# BEGIN AGENUX SUBSYSTEM\n","Subsystem agenux /unmanaged\n","# BEGIN AGENUX SUBSYSTEM\n# BEGIN AGENUX SUBSYSTEM other\n# END AGENUX SUBSYSTEM\n"}{if _,err=SSHConfig([]byte(text),"default","/bin/agenux","/run/service.sock",true);err==nil{t.Fatal("malformed or conflicting config accepted")}}
    if _,err=SSHConfig(old,"default","/bin/agenux\nMatch all","/run/service.sock",true);err==nil{t.Fatal("injected command accepted")}
}
func TestSSHReloadFailureRestoresExactSnapshot(t *testing.T){
    disk:=[]byte("old");reloads:=0
    txn:=SSHTransaction{Read:func()([]byte,error){return bytes.Clone(disk),nil},Validate:func(context.Context,[]byte)error{return nil},CompareReplace:func(expected,next []byte)error{if !bytes.Equal(disk,expected){return errors.New("conflict")};disk=bytes.Clone(next);return nil},Reload:func(context.Context)error{reloads++;if reloads==1{return errors.New("synthetic reload failure")};return nil}}
    if err:=txn.Apply(context.Background(),func([]byte)([]byte,error){return []byte("new"),nil});err==nil||string(disk)!="old"||reloads!=2{t.Fatal("rollback failed")}
}
func TestSSHUncertainCommitAndConcurrentEdit(t *testing.T){
    for _,concurrent:=range []bool{false,true}{
        disk:=[]byte("old");writes,reloads:=0,0
        txn:=SSHTransaction{Read:func()([]byte,error){return bytes.Clone(disk),nil},Validate:func(context.Context,[]byte)error{return nil},CompareReplace:func(expected,next []byte)error{
            if !bytes.Equal(disk,expected){return errors.New("conflict")};writes++;disk=bytes.Clone(next)
            if writes==1{if concurrent{disk=[]byte("administrator edit")};return errors.New("sync failure after rename")};return nil
        },Reload:func(context.Context)error{reloads++;return nil}}
        if err:=txn.Apply(context.Background(),func([]byte)([]byte,error){return []byte("new"),nil});err==nil{t.Fatal("uncertain commit hidden")}
        if concurrent{if string(disk)!="administrator edit"||writes!=1||reloads!=0{t.Fatal("overwrote concurrent edit")}}else if string(disk)!="old"||reloads!=1{t.Fatal("failed uncertain commit recovery")}
    }
}
func TestSSHValidationFailureDoesNotWrite(t *testing.T){
    txn:=SSHTransaction{Read:func()([]byte,error){return []byte("old"),nil},Validate:func(context.Context,[]byte)error{return errors.New("sshd rejected candidate")},CompareReplace:func([]byte,[]byte)error{t.Fatal("wrote rejected candidate");return nil},Reload:func(context.Context)error{t.Fatal("reloaded rejected candidate");return nil}}
    if err:=txn.Apply(context.Background(),func([]byte)([]byte,error){return []byte("new"),nil});err==nil{t.Fatal("validation failure hidden")}
}
