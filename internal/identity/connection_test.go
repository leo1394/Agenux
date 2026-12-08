package identity

import (
    "encoding/json"
    "net"
    "os"
    "os/user"
    "path/filepath"
    "testing"
    "time"
)

func TestConnectionRequiresOwnMFAAndRechecksMapping(t *testing.T){
    m,_,_:=mfaFixture(t)
    original:=Principal{UID:501,Username:"synthetic",ID:"00000000-0000-4000-8000-000000000001"}
    mapped:=original
    resolve:=func()(Principal,error){return mapped,nil}
    a:=newBoundConnection(original,resolve,m);defer a.Close()
    b:=newBoundConnection(original,resolve,m);defer b.Close()
    if _,err:=a.Authorize();err!=ErrInitialize{t.Fatal(err)}
    if err:=a.Authenticate("invalid");err!=ErrInitialize{t.Fatal(err)}
    if err:=a.Initialize();err!=nil{t.Fatal(err)}
    if err:=a.Initialize();err!=ErrInitialized{t.Fatal("reinitialized")}
    if err:=b.Initialize();err!=nil{t.Fatal(err)}
    if _,err:=a.Authorize();err!=ErrAuthentication{t.Fatal(err)}
    code:=syntheticCode(time.Now())
    if err:=a.Authenticate(code);err!=nil{t.Fatal(err)}
    p,err:=a.Authorize();if err!=nil||p!=original{t.Fatal(p,err)}
    p.Username="forged"
    if current,_:=a.Authorize();current!=original{t.Fatal("caller mutated principal")}
    if _,err:=b.Authorize();err!=ErrAuthentication{t.Fatal("authentication leaked across connections")}
    if err:=b.Authenticate(code);err!=ErrAuthentication{t.Fatal("code replayed across connections")}
    mapped.ID="00000000-0000-4000-8000-000000000002"
    if _,err:=a.Authorize();err!=ErrRevoked{t.Fatal("mapping rebind accepted")}
    if a.Context().Err()==nil{t.Fatal("revocation did not cancel context")}
    mapped=original
    if _,err:=a.Authorize();err!=ErrRevoked{t.Fatal("revoked connection revived")}
}
func TestClosedConnectionCannotAuthenticate(t *testing.T){
    m,_,_:=mfaFixture(t);p:=Principal{}
    c:=newBoundConnection(p,func()(Principal,error){return p,nil},m);c.Close()
    if err:=c.Initialize();err!=ErrRevoked{t.Fatal(err)}
    if err:=c.Authenticate("invalid");err!=ErrRevoked{t.Fatal(err)}
    if _,err:=NewConnection(nil,"",m);err==nil{t.Fatal("missing peer accepted")}
}

func TestConnectionUsesKernelIdentity(t *testing.T){
    m,_,home:=mfaFixture(t)
    account,err:=user.Current();if err!=nil{t.Fatal(err)}
    p:=Principal{UID:uint32(os.Getuid()),Username:account.Username,ID:"00000000-0000-4000-8000-000000000003"}
    data,_:=json.Marshal(map[string]any{"principals":[]Principal{p}})
    mapping:=filepath.Join(home,"principals.json")
    if err=os.WriteFile(mapping,data,0600);err!=nil{t.Fatal(err)}
    // Keep socket path short on macOS regardless of the test directory name.
    socketDir,err:=os.MkdirTemp("","ag-auth-");if err!=nil{t.Fatal(err)};defer os.RemoveAll(socketDir)
    listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:filepath.Join(socketDir,"p.sock"),Net:"unix"});if err!=nil{t.Fatal(err)};defer listener.Close()
    client,err:=net.DialUnix("unix",nil,listener.Addr().(*net.UnixAddr));if err!=nil{t.Fatal(err)};defer client.Close()
    peer,err:=listener.AcceptUnix();if err!=nil{t.Fatal(err)};defer peer.Close()
    c,err:=NewConnection(peer,mapping,m)
    if !SystemAccess(p){if err!=ErrRevoked{t.Fatal("unauthorized OS user accepted")};return}
    if err!=nil{t.Fatal(err)};defer c.Close()
    if c.principal!=p{t.Fatal("wrong kernel principal")}
    if err=c.Initialize();err!=nil{t.Fatal(err)}
    if err=c.Authenticate(syntheticCode(time.Now()));err!=nil{t.Fatal(err)}
    if result,err:=c.Authorize();err!=nil||result!=p{t.Fatal(result,err)}
    if err=os.WriteFile(mapping,[]byte(`{"principals":[]}`),0600);err!=nil{t.Fatal(err)}
    if _,err=c.Authorize();err!=ErrRevoked{t.Fatal("removed mapping still authorized")}
}
