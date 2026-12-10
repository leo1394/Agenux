//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/adapter"
    "context"
    "encoding/binary"
    "encoding/json"
    "errors"
    "io"
    "net"
    "os"
    "path/filepath"
    "reflect"
    "syscall"
    "time"
)

type OpenCodeRequest struct{Method string;Turn *PiTurnRequest;Before *int}
type openCodeReply struct{Result json.RawMessage;Error string}
func validOpenCodeRequest(r *OpenCodeRequest)bool{
    if r==nil{return false};switch r.Method{case "send":if r.Before!=nil||!validPiTurn(r.Turn){return false};var tools []json.RawMessage;return json.Unmarshal([]byte(r.Turn.Catalog),&tools)==nil&&len(tools)==0;case "history":return r.Turn==nil&&(r.Before==nil||*r.Before>=0);case "catalog":return r.Turn==nil&&r.Before==nil};return false
}
func(p *IsolatedPolicy)serveOpenCode(conn *net.UnixConn,r BrokerRequest,release func())error{
    profile,ok:=p.profiles[r.Principal]
    if !ok||profile.Native.Type!="opencode"||!validOpenCodeRequest(r.OpenCode)||r.Task!=nil||r.Run!=nil||r.PiTurn!=nil||r.Before!=nil||r.External!=nil||r.Extension!=nil||r.HistoryImport!=nil||r.Cols!=0||r.Rows!=0||r.ProjectID!=""{return ErrIsolation}
    plan:=r.Plan;n:=profile.Native
    if r.OpenCode.Method=="catalog"{
        if r.Session!=""||!reflect.DeepEqual(plan,adapter.Plan{}){return ErrIsolation};plan=adapter.Plan{Executable:n.Executable,Directory:profile.Home,Environment:append([]string{},n.Environment...)}
    }else{
        if _,err:=nativePlanArguments(n,r.Principal,r.Session,plan);err!=nil{return err};if validateOpenCodeDirectory(profile,r.Principal,r.Session)!=nil{return ErrIsolation};if plan.ProjectID!=""&&validateProjectDirectory(profile,r.Principal,plan.ProjectID)!=nil{return ErrIsolation}
    }
    if rootPath(n.Executable,false)!=nil||ownedHome(profile.Home,profile.UID)!=nil{return ErrIsolation}
    ctx,cancel:=context.WithTimeout(context.Background(),10*time.Minute);defer cancel();conn.SetReadDeadline(time.Time{})
    done:=make(chan struct{});go func(){defer close(done);var b [1]byte;conn.Read(b[:]);cancel()}();defer func(){conn.Close();<-done}()
    var result any
    entry,releaseRevision,err:=p.acquireRuntime(n,"");if err!=nil{return err};defer releaseRevision();plan.Executable=entry
    err=withOpenCode(ctx,plan,&syscall.Credential{Uid:profile.UID,Gid:profile.GID,Groups:[]uint32{},NoSetGroups:false},func(ctx context.Context,address,password string)error{
        api:=newOpenCodeAPI(address,password,plan.Directory);var err error
        switch r.OpenCode.Method{case "send":result,err=api.turn(ctx,plan.NativeID,*r.OpenCode.Turn);case "history":result,err=api.history(ctx,plan.NativeID,r.OpenCode.Before);case "catalog":result,err=api.catalog(ctx)};return err
    })
    reply:=openCodeReply{};if err!=nil{reply.Error="NATIVE_TURN_FAILED";for _,safe:=range []error{ErrPiTurnProtocol,ErrPiTurnProvider,ErrPiTurnTransport,ErrPiTurnIncomplete,adapter.ErrBinding,adapter.ErrHistory}{if errors.Is(err,safe){reply.Error=safe.Error()}}}else{reply.Result,err=json.Marshal(result);if err!=nil||len(reply.Result)>3100000{return ErrIsolation}}
    release();conn.SetWriteDeadline(time.Now().Add(5*time.Second));return writeTaskFrame(conn,reply)
}
func CallIsolatedOpenCode(ctx context.Context,socket,principal,sid string,plan adapter.Plan,request OpenCodeRequest)(json.RawMessage,error){
    if !validOpenCodeRequest(&request){return nil,ErrPiTurnProtocol};conn,err:=connectBroker(ctx,socket);if err!=nil{return nil,err};defer conn.Close();conn.SetDeadline(time.Now().Add(10*time.Minute))
    done:=make(chan struct{});defer close(done);go func(){select{case <-ctx.Done():conn.SetWriteDeadline(time.Now().Add(time.Second));conn.Write([]byte{0});conn.SetReadDeadline(time.Now().Add(7*time.Second));case <-done:}}()
    if writeTaskFrame(conn,BrokerRequest{Version:1,Operation:"opencode",Principal:principal,Session:sid,Plan:plan,OpenCode:&request})!=nil{return nil,ErrPiTurnTransport}
    var size uint32;if binary.Read(conn,binary.BigEndian,&size)!=nil{return nil,ErrPiTurnTransport};if size==0||size>3101000{return nil,ErrPiTurnProtocol};raw:=make([]byte,size);if _,err=io.ReadFull(conn,raw);err!=nil{return nil,ErrPiTurnTransport}
    var reply openCodeReply;if json.Unmarshal(raw,&reply)!=nil{return nil,ErrPiTurnProtocol};if reply.Error!=""{for _,safe:=range []error{ErrPiTurn,ErrPiTurnProtocol,ErrPiTurnProvider,ErrPiTurnTransport,ErrPiTurnIncomplete,adapter.ErrBinding,adapter.ErrHistory}{if reply.Error==safe.Error(){return nil,safe}};return nil,ErrPiTurnProtocol};if ctx.Err()!=nil{return nil,ctx.Err()};if len(reply.Result)==0{return nil,ErrPiTurnProtocol};return reply.Result,nil
}

func validateOpenCodeDirectory(profile IsolatedProfile,principal,sid string)error{
    directory:=filepath.Join(profile.Native.DataRoot,principal,sid);if rootPath(filepath.Dir(directory),true)!=nil{return ErrIsolation}
    info,err:=os.Lstat(directory);if err!=nil{return ErrIsolation};owner,ok:=info.Sys().(*syscall.Stat_t)
    if !ok||!info.IsDir()||info.Mode().Perm()!=0700||owner.Uid!=profile.UID||owner.Gid!=profile.GID||!noExtendedACL(directory){return ErrIsolation};return nil
}
