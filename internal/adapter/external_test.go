package adapter

import (
    "context"
    "encoding/json"
    "errors"
    "net"
    "net/http"
    "net/http/httptest"
    "os"
    "testing"
    "agenux-cli/internal/session"
    "agenux-cli/internal/store"
)
func externalFixture(t *testing.T)(ExternalTarget,*httptest.Server){
    t.Helper();listener,err:=net.Listen("tcp4","127.0.0.1:0");if err!=nil{t.Fatal(err)}
    server:=httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){u,p,ok:=r.BasicAuth();if !ok||u!="fixture"||p!="secret"{w.WriteHeader(401);return};w.Header().Set("Content-Type","application/json");if r.URL.Path=="/global/health"{json.NewEncoder(w).Encode(map[string]any{"healthy":true,"version":"1.19.6"});return};json.NewEncoder(w).Encode(map[string]string{"id":"ses_fixed","directory":"/fixture/project"})}));server.Listener=listener;server.Start();t.Cleanup(server.Close)
    target:=ExternalTarget{ID:"fixture",Principal:"00000000-0000-4000-8000-000000000002",Type:"opencode",Endpoint:server.URL,NativeID:"ses_fixed",Directory:"/fixture/project",Version:"1.19.6",Executable:"/opt/opencode",CredentialFile:"/root/secret"};return target,server
}
func TestExternalProbeChecksAuthVersionSessionAndNoRedirect(t *testing.T){
    target,server:=externalFixture(t);hash,err:=ExternalFingerprint(target);if err!=nil{t.Fatal(err)}
    if err=ProbeExternal(context.Background(),target,hash,"fixture","secret");err!=nil{t.Fatal(err)}
    if err=ProbeExternal(context.Background(),target,hash,"fixture","wrong");err!=ErrExternalIdentity{t.Fatal("bad auth",err)}
    changed:=target;changed.Version="other";if err=ProbeExternal(context.Background(),changed,hash,"fixture","secret");err!=ErrExternalIdentity{t.Fatal("stale binding",err)}
    changed=target;changed.NativeID="ses_missing";hash,_=ExternalFingerprint(changed);if err=ProbeExternal(context.Background(),changed,hash,"fixture","secret");err!=ErrExternalIdentity{t.Fatal("native identity",err)}
    server.Config.Handler=http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){w.Header().Set("Location","http://example.invalid");w.WriteHeader(302)})
    if err=ProbeExternal(context.Background(),target,"","fixture","secret");err!=ErrExternalAuth{t.Fatal("redirect/auth",err)}
}
func TestExternalRepositoryScopeMigrationAndStableBinding(t *testing.T){
    state,repo,owner,_:=fixture(t);target,_:=externalFixture(t);calls:=0
    e,err:=NewExternal(state,repo,[]ExternalTarget{target},func(context.Context,string,string,string)error{calls++;return nil});if err!=nil{t.Fatal(err)}
    sid,err:=e.Attach(context.Background(),owner,target.ID);if err!=nil{t.Fatal(err)};binding,found,err:=e.Binding(owner,sid);if err!=nil||!found||calls!=1||binding.NativeID!=target.NativeID{t.Fatal(binding,found,err)}
    other:=owner;other.ID="00000000-0000-4000-8000-000000000003";if len(e.List(other))!=0{t.Fatal("cross principal list")};if _,err=e.Attach(context.Background(),other,target.ID);!errors.Is(err,session.ErrNotFound){t.Fatal(err)}
    if _,_,err=e.Binding(other,sid);!errors.Is(err,session.ErrNotFound){t.Fatal("cross principal binding",err)}
    if err=repo.Archive(owner,sid,true);err!=nil{t.Fatal(err)};if _,found,err=e.Binding(owner,sid);err!=nil||!found{t.Fatal("archived origin",err)}
    target.Version="changed";next,_:=NewExternal(state,repo,[]ExternalTarget{target},e.probe);if _,_,err=next.Binding(owner,sid);err!=ErrExternalIdentity{t.Fatal("binding rebased",err)}
    if err=state.Update(func(tx *store.Tx)error{_,e:=tx.Read("native-"+sid+".json",4096,0600);if !os.IsNotExist(e){t.Fatal("managed binding created")};return nil});err!=nil{t.Fatal(err)}
}
