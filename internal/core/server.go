// Package core hosts the isolated Go candidate. It has no production CLI route
// and advertises only implemented metadata methods, never a native terminal.
package core

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/session"
    "agenux-cli/internal/task"
    "agenux-cli/internal/store"
    "agenux-cli/internal/transport"
    "bytes"
    "context"
    "encoding/json"
    "errors"
    "io"
    "net"
    "os"
    "path/filepath"
    "regexp"
    "sync"
    "strings"
    "agenux-cli/internal/terminal"
    "time"
)

var ErrClosed=errors.New("candidate core closed")
var ErrCapacity=errors.New("candidate connection limit reached")
var ErrConfig=errors.New("invalid candidate configuration")
var methods=[]string{"project.list","project.create","project.archive","project.delete","session.list","session.open","session.resume","session.archive","session.rename","session.delete","agent.status"}
var instanceName=regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
var toolName=regexp.MustCompile(`^[a-zA-Z][\w-]{0,63}$`)

type Config struct{Home string;InstanceID string;InstanceName string;AgentType string}
type Server struct{
    nativeTurn nativeTurnFunc
    imports *adapter.Imports
    extension func(context.Context,identity.Principal,string,map[string]json.RawMessage)(json.RawMessage,error)
    external *adapter.External
    nativeHistory func(context.Context,identity.Principal,string,*int)(adapter.HistoryPage,error)
    projectDirectory func(identity.Principal,string)(string,error)
    provisionProject func(context.Context,identity.Principal,string)error
    toolClients map[string]*clientCalls
    tasks *task.Ledger
    taskWorkerCancel context.CancelFunc
    taskWorkerDone chan struct{}
    taskWorkerErr error
    terminals *terminalRegistry
    config Config
    state *store.Store
    mfa *identity.MFA
    sessions *session.Repository
    mapping string
    mu sync.Mutex
    peers map[*net.UnixConn]bool
    closed bool
    done chan struct{}
    wg sync.WaitGroup
    revokeInterval time.Duration
}
func OpenCandidate(config Config)(*Server,error){
    if !filepath.IsAbs(config.Home)||!identity.ValidPrincipalID(config.InstanceID)||!instanceName.MatchString(config.InstanceName)||(config.AgentType!="pi"&&config.AgentType!="opencode"){return nil,ErrConfig}
    state,err:=store.OpenCandidate(config.Home);if err!=nil{return nil,err}
    fail:=func(err error)(*Server,error){state.Close();return nil,err}
    // Pin the instance across restarts before any session can be created.
    err=state.Update(func(tx *store.Tx)error{
        data,err:=tx.Read("go-instance.json",4096,0600)
        pin:=struct{ID string `json:"id"`;Name string `json:"name"`;Type string `json:"type"`}{config.InstanceID,config.InstanceName,config.AgentType}
        expected,_:=json.Marshal(pin)
        if os.IsNotExist(err){return tx.Write("go-instance.json",expected)}
        if err!=nil{return err}
        if !bytes.Equal(data,expected){return ErrConfig};return nil
    })
    if err!=nil{return fail(err)}
    mfa,err:=identity.LoadMFA(state);if err!=nil{return fail(err)}
    mapping:=filepath.Join(config.Home,"principals.json")
    if _,err=identity.ReadPrincipals(mapping);err!=nil{return fail(ErrConfig)}
    repository,err:=session.New(state,config.InstanceID);if err!=nil{return fail(err)}
    return &Server{config:config,state:state,mfa:mfa,sessions:repository,mapping:mapping,peers:map[*net.UnixConn]bool{},toolClients:map[string]*clientCalls{},done:make(chan struct{}),revokeInterval:2*time.Second},nil
}

func (s *Server) Close()error{
    s.mu.Lock()
    if s.closed{done:=s.done;s.mu.Unlock();<-done;return nil}
    s.closed=true
    for peer:=range s.peers{peer.Close()}
    if s.taskWorkerCancel!=nil{s.taskWorkerCancel()}
    s.mu.Unlock();s.wg.Wait()
    if s.taskWorkerDone!=nil{<-s.taskWorkerDone}
    if s.terminals!=nil{s.terminals.mu.Lock();for _,job:=range s.terminals.jobs{ctx,cancel:=context.WithTimeout(context.Background(),time.Second);job.Shutdown(ctx);cancel()};s.terminals.mu.Unlock()}
    err:=s.state.Close();if err==nil{err=s.taskWorkerErr};close(s.done);return err
}

// ServeConnection owns peer until return. Calls are serial per connection;
// bounded read-ahead observes EOF and routes reverse replies during long calls.
// at most 128 connections are admitted. No authentication state is transferable.
func (s *Server) ServeConnection(ctx context.Context,peer *net.UnixConn)error{
    if peer==nil||ctx==nil{return ErrConfig}
    s.mu.Lock()
    if s.closed{s.mu.Unlock();peer.Close();return ErrClosed}
    if len(s.peers)>=128{s.mu.Unlock();peer.Close();return ErrCapacity}
    if s.peers[peer]{s.mu.Unlock();return ErrConfig}
    s.peers[peer]=true;s.wg.Add(1);s.mu.Unlock()
    defer func(){peer.Close();s.mu.Lock();delete(s.peers,peer);s.mu.Unlock();s.wg.Done()}()
    auth,err:=identity.NewConnection(peer,s.mapping,s.mfa);if err!=nil{return err};defer auth.Close()
    done:=make(chan struct{});watchDone:=make(chan struct{})
    defer func(){close(done);<-watchDone}()
    go func(){
        defer close(watchDone)
        ticker:=time.NewTicker(s.revokeInterval);defer ticker.Stop()
        for{select{
        case <-done:return
        case <-ctx.Done():auth.Close();peer.Close();return
        case <-auth.Context().Done():peer.Close();return
        case <-ticker.C:if auth.CheckAccess()!=nil{peer.Close();return}
        }}
    }()
    reader:=transport.NewReader(peer);writer:=transport.NewWriter(peer)
    var writeMu sync.Mutex
    send:=func(message any)error{writeMu.Lock();defer writeMu.Unlock();frame,err:=json.Marshal(message);if err!=nil{return err};if err=peer.SetWriteDeadline(time.Now().Add(5*time.Second));err!=nil{return err};err=writer.WriteFrame(frame);if err!=nil{peer.Close()};return err}
    terminalPeer,err:=newTerminalPeer(func(method string,params any)error{return send(map[string]any{"jsonrpc":"2.0","method":method,"params":params})});if err!=nil{return err};if s.terminals!=nil{defer s.terminals.ownerDisconnected(terminalPeer.id)};defer terminalPeer.detach()
    calls,err:=newClientCalls(auth,send);if err!=nil{return err};terminalPeer.calls=calls
    s.mu.Lock();s.toolClients[terminalPeer.id]=calls;s.mu.Unlock()
    defer func(){calls.bind(nil);s.mu.Lock();delete(s.toolClients,terminalPeer.id);s.mu.Unlock()}()
    handshakeDeadline:=time.Now().Add(30*time.Second);authenticated:=false
    if err=peer.SetReadDeadline(handshakeDeadline);err!=nil{return err}
    type incoming struct{packet map[string]json.RawMessage;err error}
    requests:=make(chan incoming,4);readDone:=make(chan struct{})
    go func(){
        defer close(readDone);defer close(requests);defer auth.Close()
        for{
            packet,readErr:=reader.Read()
            if readErr==nil&&s.nativeTurn!=nil&&string(packet["method"])==`"task.cancel"`{
                var params map[string]json.RawMessage;err:=errTerminalParams
                if json.Unmarshal(packet["params"],&params)==nil&&len(params)==1{err=calls.cancelTurn(stringParam(params,"sessionId"))}
                if id,ok:=packet["id"];ok{if !validID(id){peer.Close();return};reply:=map[string]any{"jsonrpc":"2.0","id":id,"result":map[string]any{}};if err!=nil{delete(reply,"result");reply["error"]=map[string]any{"code":-32000,"message":safeError(err)}};if send(reply)!=nil{return}}
                continue
            }
            if readErr==nil{if _,hasMethod:=packet["method"];!hasMethod{if calls.response(packet)!=nil{readErr=transport.ErrInvalidFrame}else{continue}}}
            select{case requests<-incoming{packet,readErr}:default:peer.Close();return}
            if readErr!=nil{return}
        }
    }()
    defer func(){peer.Close();<-readDone}()
    for{
        deadline:=handshakeDeadline;if authenticated{deadline=time.Now().Add(5*time.Minute)}
        if err=peer.SetReadDeadline(deadline);err!=nil{return err}
        incoming,ok:=<-requests;if !ok{return nil};packet:=incoming.packet
        if incoming.err!=nil{if incoming.err==io.EOF{return nil};return incoming.err}
        if auth.Context().Err()!=nil{return nil}
        id,hasID:=packet["id"]
        var method string
        if json.Unmarshal(packet["method"],&method)!=nil||method==""||hasID&&!validID(id){return transport.ErrInvalidFrame}
        params:=map[string]json.RawMessage{}
        if raw:=packet["params"];len(raw)>0&&!bytes.Equal(raw,[]byte("null")){
            if json.Unmarshal(raw,&params)!=nil||params==nil{return transport.ErrInvalidFrame}
        }
        var result any;var callErr error
        if method=="session.recover"{result,callErr=s.recoverExclusive(auth,terminalPeer,params)
        }else if method=="session.open"&&len(params["exclusive"])>0&&string(params["exclusive"])!="false"{
            if string(params["exclusive"])!="true"{callErr=errTerminalParams}else{result,callErr=s.openExclusive(auth,terminalPeer,params)}
        }else if (method=="session.rename"||method=="session.archive"||method=="session.delete")&&s.terminals!=nil{
            sid:=stringParam(params,"sessionId");callErr=s.checkSessionEdit(auth,terminalPeer,sid)
            if callErr==nil{if method=="session.delete"{callErr=s.deleteTerminalSession(auth,sid);result=map[string]any{}}else{result,callErr=s.dispatch(auth,method,params)}}
        }else if s.nativeTurn!=nil&&(method=="message/send"||method=="task.send"){
            peer.SetReadDeadline(time.Now().Add(11*time.Minute));result,callErr=s.turnCall(auth,terminalPeer,method,params)
        }else if s.tasks!=nil&&(strings.HasPrefix(method,"grant.")||strings.HasPrefix(method,"tasks.")||method=="delegated.call"){
            result,callErr=s.taskCall(auth,method,params)
        }else if s.terminals!=nil&&(strings.HasPrefix(method,"terminal.")||method=="session.stop"){
            result,callErr=s.terminalCall(auth,terminalPeer,method,params)
        }else{
            result,callErr=s.dispatch(auth,method,params)
        }
        if callErr==nil{
            if method=="initialize"{var catalog any;json.Unmarshal(params["tools"],&catalog);canonical,_:=json.Marshal(catalog);terminalPeer.catalog=string(canonical)}
            if method=="session.archive"&&result.(map[string]any)["archived"]==true&&terminalPeer.current==stringParam(params,"sessionId"){terminalPeer.detach();terminalPeer.current=""}
            if method=="session.recover"||method=="session.open"||method=="session.resume"{terminalPeer.detach();terminalPeer.current=result.(map[string]string)["sessionId"]}
        }
        if method=="auth.verify"&&callErr==nil{authenticated=true}
        if !hasID{continue}
        response:=map[string]any{"jsonrpc":"2.0","id":id}
        if callErr!=nil{response["error"]=map[string]any{"code":-32000,"message":safeError(callErr)}}else{response["result"]=result}
        if err=send(response);err!=nil{return err}
    }
}
func validID(raw json.RawMessage)bool{
    if bytes.Equal(raw,[]byte("null")){return true}
    var value string;if json.Unmarshal(raw,&value)==nil{return true}
    var number json.Number;return json.Unmarshal(raw,&number)==nil
}
func stringParam(params map[string]json.RawMessage,key string)string{var value string;json.Unmarshal(params[key],&value);return value}
func (s *Server) dispatch(auth *identity.Connection,method string,p map[string]json.RawMessage)(any,error){
    empty:=map[string]any{}
    if method=="initialize"{
        if !validInitialize(p){return nil,identity.ErrInitialized}
        if err:=auth.Initialize();err!=nil{return nil,err}
        return s.initializeResult(),nil
    }
    if method=="auth.verify"{return empty,auth.Authenticate(stringParam(p,"code"))}
    principal,err:=auth.Authorize();if err!=nil{return nil,err}
    switch method{
    case "agent.info":return map[string]any{"instanceId":s.config.InstanceID,"instanceName":s.config.InstanceName,"platform":"a2x","type":s.config.AgentType,"name":"Agenux","version":"0.1.2-go","a2xVersion":1,"a2aVersion":"1.0.0","legacyA2aVersion":"0.3.0","principal":map[string]string{"id":principal.ID,"username":principal.Username},"capabilities":s.capabilities(),"methods":s.advertisedMethods()},nil
    case "skill.search","skill.install","composer.catalog":if s.extension==nil{return nil,errUnsupported};return s.extension(auth.Context(),principal,method,p)
    case "agent.status":return s.activityStatus(principal)
    case "project.list","project.create","project.archive","project.delete":return s.projectCall(auth.Context(),principal,method,p)
    case "session.discover":if s.imports==nil{return nil,errUnsupported};if len(p)!=0{return nil,errTerminalParams};rows,err:=s.imports.Discover(auth.Context(),principal);return map[string]any{"candidates":rows},err
    case "session.import":if s.imports==nil{return nil,errUnsupported};if len(p)!=1||stringParam(p,"candidateId")==""{return nil,errTerminalParams};return s.imports.Import(auth.Context(),principal,stringParam(p,"candidateId"))
    case "session.external.list":if s.external==nil{return nil,errUnsupported};return map[string]any{"targets":s.external.List(principal)},nil
    case "session.external.attach":if s.external==nil{return nil,errUnsupported};if len(p)!=1||stringParam(p,"targetId")==""{return nil,adapter.ErrExternalConfig};id,err:=s.external.Attach(auth.Context(),principal,stringParam(p,"targetId"));return map[string]string{"sessionId":id},err
    case "session.list":
        archived,err:=archiveParam(p,false);if err!=nil{return nil,err}
        rows,err:=s.sessions.List(principal);if err!=nil{return nil,err}
        result:=[]map[string]any{}
        for _,row:=range rows{
            if row.Archived!=archived{continue}
            count:=0;exclusive:=false;available:=true;state:="exited"
            if s.terminals!=nil{s.terminals.mu.Lock();if job:=s.terminals.jobs[principal.ID+":"+row.ID];job!=nil{snapshot:=job.Snapshot();count=snapshot.Attachments;available=snapshot.Controller=="";if !snapshot.Finished{state="running"}};exclusive=s.terminals.exclusive[principal.ID+":"+row.ID]!="";s.terminals.mu.Unlock()}
            project:="";if row.ProjectID!=""{v,e:=s.sessions.ProjectByID(principal,row.ProjectID);if e!=nil{return nil,e};project=v.Name}
            origin:="managed";if s.imports!=nil{found,e:=s.imports.Recorded(principal,row.ID);if e!=nil{return nil,e};if found{origin="external-history"}};if s.external!=nil{_,found,e:=s.external.Recorded(principal,row.ID);if e!=nil{return nil,e};if found{origin="external-service"}}
            result=append(result,map[string]any{"project":project,"id":row.ID,"name":row.Name,"archived":row.Archived,"terminalAttached":count>0,"attachmentCount":count,"exclusive":exclusive,"controlAvailable":available&&!exclusive,"processState":state,"origin":origin})
        }
        return map[string]any{"sessions":result},nil
    case "session.open":
        project:="";if raw:=p["project"];len(raw)>0{if string(raw)=="null"||json.Unmarshal(raw,&project)!=nil{return nil,session.ErrInvalidName}}
        id,err:=s.sessions.OpenProject(principal,project);return map[string]string{"sessionId":id},err
    case "session.resume":
        id:=stringParam(p,"sessionId");_,err:=s.sessions.Usable(principal,id);return map[string]string{"sessionId":id},err
    case "session.archive":
        archived,err:=archiveParam(p,true);if err!=nil{return nil,err}
        id:=stringParam(p,"sessionId");err=s.archiveSession(principal,id,archived);return map[string]any{"sessionId":id,"archived":archived},err
    case "session.history":return s.historyCall(auth.Context(),principal,p)
    case "session.rename":return empty,s.sessions.Rename(principal,stringParam(p,"sessionId"),stringParam(p,"name"))
    case "session.delete":return empty,s.sessions.Delete(principal,stringParam(p,"sessionId"))
    default:return nil,errUnsupported
    }
}
var errUnsupported=errors.New("METHOD_NOT_SUPPORTED")
func safeError(err error)string{
    for _,known:=range []error{errExclusive,execution.ErrPiTurnTransport,execution.ErrPiTurnProtocol,execution.ErrPiTurnProvider,execution.ErrPiTurnIncomplete,execution.ErrPiTurn,execution.ErrIsolation,adapter.ErrProfile,adapter.ErrBinding,adapter.ErrUncertain,adapter.ErrNative,adapter.ErrHistoryConfig,adapter.ErrHistorySource,adapter.ErrHistoryBusy,adapter.ErrImportUnsupported,adapter.ErrImportFailed,adapter.ErrImportDeleted,adapter.ErrImportConflict,adapter.ErrExternalConfig,adapter.ErrExternalIdentity,adapter.ErrExternalAuth,adapter.ErrExternalUnavailable,adapter.ErrExternalUnsupported,task.ErrA2AInput,task.ErrA2AContent,task.ErrA2ANotFound,task.ErrA2ATerminal,task.ErrA2ACancel,task.ErrA2APush,task.ErrA2AMethod,task.ErrDenied,task.ErrUnavailable,task.ErrRequest,task.ErrConflict,task.ErrLimit,identity.ErrInitialize,identity.ErrInitialized,identity.ErrAuthentication,identity.ErrRevoked,errProjectBusy,session.ErrProject,session.ErrProjectExists,session.ErrProjectPending,session.ErrProjectSessions,session.ErrNotFound,session.ErrArchived,errArchiveParams,session.ErrInvalidName,session.ErrLimit,errUnsupported,errTerminalParams,errBusy,terminal.ErrStale,terminal.ErrReadOnly,terminal.ErrCatalog,terminal.ErrInFlight,terminal.ErrDetached,terminal.ErrCursor,terminal.ErrRun,terminal.ErrMode,terminal.ErrConflict,terminal.ErrInput,terminal.ErrLimit,terminal.ErrDimensions,terminal.ErrNotFound}{if errors.Is(err,known){return known.Error()}}
    return "OPERATION_FAILED"
}
func validInitialize(p map[string]json.RawMessage)bool{
    var version float64;if json.Unmarshal(p["version"],&version)!=nil||version!=1{return false}
    var tools []struct{Name string `json:"name"`;Description *string `json:"description"`;InputSchema struct{Type string `json:"type"`} `json:"inputSchema"`}
    raw:=p["tools"];if len(raw)==0||bytes.Equal(raw,[]byte("null"))||json.Unmarshal(raw,&tools)!=nil||len(tools)>64{return false}
    seen:=map[string]bool{}
    for _,tool:=range tools{if !toolName.MatchString(tool.Name)||tool.Name=="read_release_log"||seen[tool.Name]||tool.Description==nil||tool.InputSchema.Type!="object"{return false};seen[tool.Name]=true}
    return true
}
