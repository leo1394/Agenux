package core

import (
    "agenux-cli/internal/identity"
    "testing"
    "time"
)

func TestInstanceRealmsAndCapabilities(t *testing.T){
    id:="1df107af-55f0-489d-b09f-8b9c80c78886"
    owner:=identity.PersonalSubject(id,identity.Principal{Username:"test",ID:id})
    app:=identity.ConsumerSubject("issuer","tenant","app",id,id,"native grants chat:send",time.Now().Add(time.Minute))
    for _,kind:=range []string{"pi","opencode","codex"}{
        native,e:=ResolveInstance(identity.Personal,id,kind);if e!=nil{t.Fatal(e)}
        text,e:=ResolveInstance(identity.Consumer,id,kind);if e!=nil{t.Fatal(e)}
        if _,e=native.Sessions(owner,identity.NativeAccess);e!=nil{t.Fatal(e)}
        if _,e=text.Sessions(owner,identity.NativeAccess);e==nil{t.Fatal("native identity entered consumer service")}
        m,e:=text.Sessions(app,identity.SendText);if e!=nil{t.Fatal(e)}
        if native.Check(m,app.Resource().Owner,identity.SendText)==nil{t.Fatal("app entered native service")}
        if _,e=native.Sessions(owner,identity.ManageGrants);e!=nil{t.Fatal(kind,"task capability")}
        if _,e=native.Sessions(owner,identity.CallClientTool);(e==nil)!=(kind=="pi"){t.Fatal(kind,"tool capability")}
    }
    for _,realm:=range []identity.Realm{identity.Personal,identity.Delegated,identity.Consumer}{
        if _,e:=ResolveInstance(realm,id,"chat-completions");e==nil{t.Fatal("removed endpoint accepted",realm)}
    }
    if _,e:=ResolveInstance(identity.Consumer,id,"unknown");e==nil{t.Fatal("unknown adapter")}
}
