package identity

import (
    "testing"
    "time"
)

func TestAuthorityMatrix(t *testing.T){
    now:=time.Unix(1900000000,0)
    exp:=now.Add(time.Minute)
    instance:="11418610-ae6a-4882-a6b7-275101ad506d"
    p:=Principal{ID:"5248ec0f-27d0-4ab4-b3f5-94eec64931b7",Username:"owner"}
    owner:=PersonalSubject(instance,p)
    grant:=DelegatedSubject(instance,p,"91b66e0b-d4f7-4a44-bcca-1941490178ed",exp)
    app:=ConsumerSubject("issuer","tenant","app",p.ID,instance,"session:read chat:send native delegated grants client-tool session:create-extra",exp)
    for _,tc:=range []struct{s Subject;allowed map[Action]bool}{
        {owner,map[Action]bool{OpenSession:true,ReadSession:true,NativeAccess:true,CallClientTool:true,ManageGrants:true}},
        {grant,map[Action]bool{ExecuteGrant:true}},
        {app,map[Action]bool{ReadSession:true,SendText:true}},
        {Subject{},nil},
    }{
        target:=tc.s.Resource()
        for _,action:=range []Action{OpenSession,ReadSession,SendText,NativeAccess,ManageGrants,ExecuteGrant,CallClientTool,"unknown"}{
            if tc.s.Allows(target,action,now)!=tc.allowed[action]{t.Fatalf("realm %d action %s",target.Realm,action)}
            if target.Realm!=Personal&&tc.s.Allows(target,action,exp){t.Fatal("expired authority")}
            for _,change:=range []func(*Resource){
                func(r *Resource){r.Instance+="x"},func(r *Resource){r.Owner+="x"},
                func(r *Resource){r.Realm++},func(r *Resource){r.Grant+="x"},
            }{
                other:=target;change(&other)
                if tc.s.Allows(other,action,now){t.Fatal("cross-resource access")}
            }
        }
    }
    for i:=0;i<5;i++{
        keys:=[]string{"issuer","tenant","app",p.ID,instance};keys[i]+="-2"
        other:=ConsumerSubject(keys[0],keys[1],keys[2],keys[3],keys[4],"session:read",exp)
        if other.Resource().Owner==app.Resource().Owner{t.Fatalf("partition %d ignored",i)}
    }
}
