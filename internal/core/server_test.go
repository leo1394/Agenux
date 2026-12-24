package core

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/transport/a2x"
    "context"
    "crypto/hmac"
    "crypto/sha1"
    "encoding/binary"
    "encoding/json"
    "fmt"
    "net"
    "os"
    "os/user"
    "path/filepath"
    "testing"
    "time"
)

const testKey="12345678901234567890"
func codeAt(now time.Time)string{
    var data [8]byte;binary.BigEndian.PutUint64(data[:],uint64(now.Unix()/30))
    mac:=hmac.New(sha1.New,[]byte(testKey));mac.Write(data[:]);digest:=mac.Sum(nil);offset:=digest[19]&15
    return fmt.Sprintf("%06d",(binary.BigEndian.Uint32(digest[offset:offset+4])&0x7fffffff)%1000000)
}
func fixture(t *testing.T)(*Server,identity.Principal){return agentFixture(t,"pi")}
func agentFixture(t *testing.T,kind string)(*Server,identity.Principal){
    t.Helper();account,err:=user.Current();if err!=nil{t.Fatal(err)}
    p:=identity.Principal{UID:uint32(os.Getuid()),Username:account.Username,ID:"00000000-0000-4000-8000-000000000001"}
    if !identity.SystemAccess(p){t.Skip("host user lacks required admin/agenux-access membership; no bypass used")}
    home:=t.TempDir();os.Chmod(home,0700)
    if err=os.WriteFile(filepath.Join(home,"mfa.key"),[]byte(testKey),0600);err!=nil{t.Fatal(err)}
    data,_:=json.Marshal(map[string]any{"principals":[]identity.Principal{p}})
    if err=os.WriteFile(filepath.Join(home,"principals.json"),data,0600);err!=nil{t.Fatal(err)}
    s,err:=OpenCandidate(Config{Home:home,InstanceID:"00000000-0000-4000-8000-000000000002",InstanceName:"synthetic-candidate",AgentType:kind,BuildVersion:"test-release"});if err!=nil{t.Fatal(err)}
    s.revokeInterval=20*time.Millisecond
    t.Cleanup(func(){s.Close()});return s,p
}
func connect(t *testing.T,s *Server,ctx context.Context)(*net.UnixConn,<-chan error){
    t.Helper();dir,err:=os.MkdirTemp("","ag-core-");if err!=nil{t.Fatal(err)};t.Cleanup(func(){os.RemoveAll(dir)})
    listener,err:=net.ListenUnix("unix",&net.UnixAddr{Name:filepath.Join(dir,"s"),Net:"unix"});if err!=nil{t.Fatal(err)};defer listener.Close()
    client,err:=net.DialUnix("unix",nil,listener.Addr().(*net.UnixAddr));if err!=nil{t.Fatal(err)};t.Cleanup(func(){client.Close()})
    peer,err:=listener.AcceptUnix();if err!=nil{t.Fatal(err)}
    done:=make(chan error,1);go func(){done<-s.ServeConnection(ctx,peer)}()
    return client,done
}
type rpcClient struct{peer *net.UnixConn;reader *a2x.Reader;sequence int}
func rpc(peer *net.UnixConn)*rpcClient{return &rpcClient{peer:peer,reader:a2x.NewReader(peer)}}
func (c *rpcClient) call(t *testing.T,method string,params any)map[string]json.RawMessage{
    t.Helper();c.sequence++;request,_:=json.Marshal(map[string]any{"jsonrpc":"2.0","id":c.sequence,"method":method,"params":params})
    c.peer.SetDeadline(time.Now().Add(3*time.Second))
    if _,err:=c.peer.Write(append(request,'\n'));err!=nil{t.Fatal(err)}
    response,err:=c.reader.Read();if err!=nil{t.Fatal(err)}
    for len(response["method"])>0{response,err=c.reader.Read();if err!=nil{t.Fatal(err)}}
    if string(response["id"])!=fmt.Sprint(c.sequence){t.Fatal("response correlation failed")}
    return response
}
func errorMessage(t *testing.T,response map[string]json.RawMessage)string{
    t.Helper();var err struct{Code int;Message string};if json.Unmarshal(response["error"],&err)!=nil{t.Fatal("expected RPC error")};if err.Code!=-32000{t.Fatal(err.Code)};return err.Message
}
func initialized(t *testing.T,c *rpcClient){
    t.Helper();response:=c.call(t,"initialize",map[string]any{"version":1,"tools":[]any{}})
    var result struct{Terminal bool;MFARequired bool};if json.Unmarshal(response["result"],&result)!=nil||!result.MFARequired{t.Fatal("false candidate capability")}
}
func authenticated(t *testing.T,c *rpcClient,now time.Time){
    t.Helper();initialized(t,c);response:=c.call(t,"auth.verify",map[string]string{"code":codeAt(now)})
    if string(response["result"])!="{}"{t.Fatal("authentication failed")}
}
func TestCandidateAuthenticatedMetadataAndScope(t *testing.T){
    s,principal:=fixture(t);peer,done:=connect(t,s,context.Background());c:=rpc(peer)
    if got:=errorMessage(t,c.call(t,"session.list",map[string]any{}));got!="Initialize first"{t.Fatal(got)}
    initialized(t,c)
    if got:=errorMessage(t,c.call(t,"session.open",map[string]any{}));got!="MFA verification required"{t.Fatal(got)}
    if got:=errorMessage(t,c.call(t,"auth.verify",map[string]string{"code":"invalid"}));got!="MFA verification required"{t.Fatal(got)}
    response:=c.call(t,"auth.verify",map[string]string{"code":codeAt(time.Now())});if string(response["result"])!="{}"{t.Fatal("MFA failed")}
    response=c.call(t,"agent.info",map[string]any{})
    var info struct{Version string;Principal struct{ID string};Capabilities struct{NativePty bool};Methods []string}
    if json.Unmarshal(response["result"],&info)!=nil||info.Version!="test-release"||info.Principal.ID!=principal.ID||info.Capabilities.NativePty{t.Fatal("wrong identity or capabilities")}
    other:=principal;other.ID="00000000-0000-4000-8000-000000000099"
    foreign,err:=s.sessions.Open(other);if err!=nil{t.Fatal(err)}
    for _,id:=range []string{foreign,"00000000-0000-4000-8000-000000000098"}{
        for _,method:=range []string{"session.resume","session.rename","session.delete"}{
            got:=errorMessage(t,c.call(t,method,map[string]string{"sessionId":id,"name":"x","principalId":other.ID}))
            if got!="SESSION_NOT_FOUND"{t.Fatal(method,got)}
        }
    }
    response=c.call(t,"session.open",map[string]string{"principalId":other.ID})
    var opened struct{SessionID string};if json.Unmarshal(response["result"],&opened)!=nil||opened.SessionID==""{t.Fatal("open failed")}
    if _,err=s.sessions.Find(principal,opened.SessionID);err!=nil{t.Fatal("request controlled owner")}
    response=c.call(t,"session.list",map[string]any{})
    var list struct{Sessions []struct{ID string}};if json.Unmarshal(response["result"],&list)!=nil||len(list.Sessions)!=1||list.Sessions[0].ID!=opened.SessionID{t.Fatal("list leaked scope")}
    var titles struct{Sessions []struct{Title string}}
    if json.Unmarshal(response["result"],&titles)!=nil||titles.Sessions[0].Title!=s.config.AgentType+" · "+opened.SessionID[:8]{t.Fatal("missing session label")}
    c.call(t,"session.rename",map[string]string{"sessionId":opened.SessionID,"name":"发布检查"})
    response=c.call(t,"session.list",map[string]any{})
    if json.Unmarshal(response["result"],&titles)!=nil||len(titles.Sessions)!=1||titles.Sessions[0].Title!="发布检查"{t.Fatal("missing custom title")}
    if got:=errorMessage(t,c.call(t,"terminal.open",map[string]string{"sessionId":opened.SessionID}));got!="METHOD_NOT_SUPPORTED"{t.Fatal(got)}
    if result:=c.call(t,"session.delete",map[string]string{"sessionId":opened.SessionID});string(result["result"])!="{}"{t.Fatal("delete failed")}
    peer.Close();select{case err:=<-done:if err!=nil{t.Fatal(err)};case <-time.After(3*time.Second):t.Fatal("EOF did not close server connection")}
}
func TestIdleMappingRevocationClosesSocket(t *testing.T){
    s,_:=fixture(t);peer,done:=connect(t,s,context.Background());c:=rpc(peer);authenticated(t,c,time.Now())
    if err:=os.WriteFile(s.mapping,[]byte(`{"principals":[]}`),0600);err!=nil{t.Fatal(err)}
    peer.SetReadDeadline(time.Now().Add(3*time.Second));if _,err:=c.reader.Read();err==nil{t.Fatal("revoked socket remained open")}
    select{case <-done:case <-time.After(3*time.Second):t.Fatal("revocation watcher leaked")}
}
func TestContextCancellationAndShutdown(t *testing.T){
    s,_:=fixture(t);ctx,cancel:=context.WithCancel(context.Background());peer,done:=connect(t,s,ctx)
    initialized(t,rpc(peer));cancel()
    select{case <-done:case <-time.After(3*time.Second):t.Fatal("cancel did not interrupt read")}
    peer2,done2:=connect(t,s,context.Background());initialized(t,rpc(peer2))
    if err:=s.Close();err!=nil{t.Fatal(err)}
    select{case <-done2:case <-time.After(3*time.Second):t.Fatal("shutdown leaked connection")}
}
func TestCandidateInstancePinCannotRebind(t *testing.T){
    s,_:=fixture(t);config:=s.config;s.Close();config.InstanceID="00000000-0000-4000-8000-000000000088"
    next,err:=OpenCandidate(config);if err!=ErrConfig{if next!=nil{next.Close()};t.Fatal("instance rebind accepted",err)}
}
func TestCandidateRejectsTruncatedFrame(t *testing.T){
    s,_:=fixture(t);peer,done:=connect(t,s,context.Background());peer.Write([]byte(`{"jsonrpc":"2.0","method":"initialize"}`));peer.CloseWrite()
    select{case err:=<-done:if err!=a2x.ErrTruncatedFrame{t.Fatal(err)};case <-time.After(3*time.Second):t.Fatal("truncated frame hung")}
}

func TestSecondConnectionDoesNotInheritAuthentication(t *testing.T){
    s,_:=fixture(t);peer,_:=connect(t,s,context.Background());authenticated(t,rpc(peer),time.Now())
    second,_:=connect(t,s,context.Background());c:=rpc(second);initialized(t,c)
    if got:=errorMessage(t,c.call(t,"agent.info",map[string]any{}));got!="MFA verification required"{t.Fatal("authentication inherited",got)}
}
func TestNumericRequestIDIsNotRounded(t *testing.T){
    s,_:=fixture(t);peer,_:=connect(t,s,context.Background())
    request:=`{"jsonrpc":"2.0","id":9007199254740993,"method":"initialize","params":{"version":1,"tools":[]}}`+"\n"
    peer.SetDeadline(time.Now().Add(3*time.Second));if _,err:=peer.Write([]byte(request));err!=nil{t.Fatal(err)}
    response,err:=a2x.NewReader(peer).Read();if err!=nil{t.Fatal(err)}
    if string(response["id"])!="9007199254740993"{t.Fatal("numeric ID rounded")}
}
func TestInitializeCatalogValidation(t *testing.T){
    for _,input:=range []string{
        `{"version":1,"tools":null}`,
        `{"version":2,"tools":[]}`,
        `{"version":1,"tools":[{"name":"x","inputSchema":{"type":"object"}}]}`,
        `{"version":1,"tools":[{"name":"read_release_log","description":"reserved","inputSchema":{"type":"object"}}]}`,
        `{"version":1,"tools":[{"name":"x","description":"a","inputSchema":{"type":"object"}},{"name":"x","description":"b","inputSchema":{"type":"object"}}]}`,
    }{
        var p map[string]json.RawMessage;json.Unmarshal([]byte(input),&p)
        if validInitialize(p){t.Fatal("invalid catalog accepted")}
    }
    var p map[string]json.RawMessage;json.Unmarshal([]byte(`{"version":1,"tools":[{"name":"x","description":"","inputSchema":{"type":"object"}}]}`),&p)
    if !validInitialize(p){t.Fatal("valid single-character tool rejected")}
}
