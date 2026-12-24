// Package core binds authenticated callers to instances and their permitted operations.
package core

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/session"
    "agenux-cli/internal/task"
    "agenux-cli/internal/store"
    "agenux-cli/internal/transport/a2x"
    "bytes"
    "context"
    "encoding/json"
    "errors"
    "net"
    "os"
    "path/filepath"
    "regexp"
    "sync"
    "agenux-cli/internal/terminal"
    "time"
)

var ErrClosed=errors.New("candidate core closed")
var ErrCapacity=a2x.ErrCapacity
var ErrConfig=errors.New("invalid candidate configuration")
var methods=[]string{"project.list","project.create","project.archive","project.delete","session.list","session.open","session.resume","session.archive","session.rename","session.delete","agent.status"}
var instanceName=regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

type Config struct{
    Home string
    InstanceID string
    InstanceName string
    AgentType string
    A2XSlotMode SlotMode `json:",omitempty"`
    A2XMaxSlots int `json:",omitempty"`
    BuildVersion string `json:"-"`
}
type Server struct{
    bindings *nativeBindings
    grant *nativeSession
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
    peers a2x.Connections
    nativeSlots chan struct{}
    closed bool
    done chan struct{}
    wg sync.WaitGroup
    revokeInterval time.Duration
}
func OpenCandidate(config Config)(*Server,error){
    if !adapter.Lookup(config.AgentType).System(){return nil,ErrConfig}
    return openCore(config)
}
func openCore(config Config)(*Server,error){
    if !config.ValidA2XSlots()||!filepath.IsAbs(config.Home)||!identity.ValidPrincipalID(config.InstanceID)||!instanceName.MatchString(config.InstanceName){return nil,ErrConfig}
    if config.BuildVersion==""{config.BuildVersion="dev"}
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
    server:=&Server{config:config,state:state,mfa:mfa,sessions:repository,mapping:mapping,toolClients:map[string]*clientCalls{},done:make(chan struct{}),revokeInterval:2*time.Second}
    server.configureA2XSlots()
    return server,nil
}

func (s *Server) Close()error{
    s.mu.Lock()
    if s.closed{done:=s.done;s.mu.Unlock();<-done;return nil}
    s.closed=true
    if s.bindings!=nil{for _,view:=range s.bindings.views{view.grant.cancel()}}
    s.peers.Close()
    if s.taskWorkerCancel!=nil{s.taskWorkerCancel()}
    s.mu.Unlock();s.peers.Wait();s.wg.Wait()
    if s.taskWorkerDone!=nil{<-s.taskWorkerDone}
    if s.terminals!=nil{s.terminals.mu.Lock();for _,job:=range s.terminals.jobs{ctx,cancel:=context.WithTimeout(context.Background(),time.Second);job.Shutdown(ctx);cancel()};s.terminals.mu.Unlock()}
    err:=s.state.Close();if err==nil{err=s.taskWorkerErr};close(s.done);return err
}

// ServeConnection owns peer until return. Calls are serial per connection;
// bounded read-ahead observes EOF and routes reverse replies during long calls.
// at most 128 connections are admitted. No authentication state is transferable.
func (s *Server) ServeConnection(ctx context.Context,peer *net.UnixConn)error{
    if peer==nil||ctx==nil{return ErrConfig}
    s.mu.Lock();release,err:=s.peers.Accept(peer);s.mu.Unlock()
    if err==net.ErrClosed{return ErrClosed}
    if err==a2x.ErrDuplicate{return ErrConfig};if err!=nil{return err};defer release()
    auth,err:=identity.NewConnection(peer,s.mapping,s.mfa);if err!=nil{return err};defer auth.Close()
    send:=a2x.Outbound(a2x.Sender(peer))
    terminalPeer,err:=newTerminalPeer(send.Notify);if err!=nil{return err};if s.terminals!=nil{defer s.terminals.ownerDisconnected(terminalPeer.id)};defer terminalPeer.detach()
    calls,err:=s.newClientCalls(auth,send);if err!=nil{return err};terminalPeer.calls=calls
    s.mu.Lock();s.toolClients[terminalPeer.id]=calls;s.mu.Unlock()
    defer func(){calls.bind(nil);s.mu.Lock();delete(s.toolClients,terminalPeer.id);s.mu.Unlock()}()
    control:=&a2x.Control{LongTurns:s.nativeTurn!=nil,Close:auth.Close,Response:calls.response,InTurn:calls.inTurn,TurnStarted:calls.turnStarted,Busy:safeError(errBusy),Capacity:ErrCapacity}
    if s.nativeTurn!=nil{control.Cancel=a2x.CancelSession(calls.cancelTurn,safeError(errTerminalParams),safeError)}
    current:=s
    refused:=false
    var stop func()bool
    defer func(){
        if stop!=nil{
            stop()
            current.terminals.ownerDisconnected(terminalPeer.id)
            current.mu.Lock();delete(current.toolClients,terminalPeer.id);current.mu.Unlock()
        }
    }()
    return a2x.Run(ctx,auth.Context(),peer,s.revokeInterval,auth.CheckAccess,control,send,func(request a2x.Request)(any,string){
        if refused{return nil,safeError(task.ErrDenied)}
        if request.Route()==a2x.BindNative{
            // A pipelined request after a failed bind must never fall through
            // to the SSH owner's session. A new connection is required.
            refused=true
            if current!=s||terminalPeer.job!=nil||terminalPeer.current!=""||request.ID==nil{return nil,safeError(task.ErrDenied)}
            owner,e:=s.authorize(auth,identity.ManageGrants);if e!=nil{return nil,safeError(e)}
            view,e:=s.bindNative(owner,stringParam(request.Params,"grantId"),stringParam(request.Params,"credential"))
            if e!=nil{return nil,safeError(e)}
            current=view
            refused=false
            calls.mu.Lock();calls.server=view;calls.mu.Unlock()
            view.mu.Lock();view.toolClients[terminalPeer.id]=calls;view.mu.Unlock()
            stop=context.AfterFunc(view.grant.ctx,auth.Close)
            return view.dispatchInfo(auth)
        }
        return current.handleRequest(auth,terminalPeer,request)
    })
}

func(s *Server)dispatchInfo(auth *identity.Connection)(any,string){
    info,err:=s.dispatch(auth,"agent.info",nil)
    if err!=nil{return nil,safeError(err)}
    return info,""
}
func(s *Server)handleRequest(auth *identity.Connection,terminalPeer *terminalPeer,request a2x.Request)(any,string){
        route:=request.Route()
        id,method,params:=request.ID,request.Method,request.Params
        var result any;var callErr error
        if route==a2x.Recover{result,callErr=s.recoverExclusive(auth,terminalPeer,params)
        }else if route==a2x.Exclusive{
            if string(params["exclusive"])!="true"{callErr=errTerminalParams}else{result,callErr=s.openExclusive(auth,terminalPeer,params)}
        }else if route==a2x.Edit&&s.terminals!=nil{
            sid:=stringParam(params,"sessionId");callErr=s.checkSessionEdit(auth,terminalPeer,sid)
            if callErr==nil{if method=="session.delete"{callErr=s.deleteTerminalSession(auth,sid);result=map[string]any{}}else{result,callErr=s.dispatch(auth,method,params)}}
        }else if s.nativeTurn!=nil&&route==a2x.Turn{
            result,callErr=s.turnCall(auth,terminalPeer,method,params)
        }else if s.grant!=nil&&route==a2x.Tasks{
            result,callErr=s.nativeTaskCall(auth,terminalPeer,method,params)
        }else if s.tasks!=nil&&route==a2x.Tasks{
            result,callErr=s.taskCall(auth,method,params)
        }else if s.terminals!=nil&&route==a2x.Terminal{
            result,callErr=s.terminalCall(auth,terminalPeer,method,params)
        }else{
            result,callErr=s.dispatch(auth,method,params)
        }
        if callErr==nil{
            if method=="initialize"{var catalog any;json.Unmarshal(params["tools"],&catalog);canonical,_:=json.Marshal(catalog);terminalPeer.catalog=string(canonical)}
            if method=="session.archive"&&result.(map[string]any)["archived"]==true&&terminalPeer.current==stringParam(params,"sessionId"){terminalPeer.detach();terminalPeer.current=""}
            if method=="session.recover"||method=="session.open"||method=="session.resume"{terminalPeer.detach();terminalPeer.current=result.(map[string]string)["sessionId"]}
        }
        if page,ok:=result.(adapter.HistoryPage);ok&&callErr==nil&&id!=nil{
            result,callErr=fitHistoryPage(page,id)
        }
        if callErr!=nil{return nil,safeError(callErr)}
        return result,""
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
    principal,err:=s.authorize(auth,identity.NativeAccess);if err!=nil{return nil,err}
    switch method{
    case "agent.info":return map[string]any{"instanceId":s.config.InstanceID,"instanceName":s.config.InstanceName,"platform":"a2x","type":s.config.AgentType,"name":"Agenux","version":s.config.BuildVersion,"a2xVersion":1,"a2aVersion":"1.0.0","legacyA2aVersion":"0.3.0","principal":map[string]string{"id":principal.ID,"username":principal.Username},"capabilities":s.capabilities(),"methods":s.advertisedMethods()},nil
    case "skill.search","skill.install","plugins.list","plugins.info","plugins.search","plugins.install","plugins.enable","plugins.disable","plugins.update","plugins.remove","composer.catalog":if s.extension==nil{return nil,errUnsupported};return s.extension(s.operationContext(auth),principal,method,p)
    case "agent.status":return s.activityStatus(principal)
    case "project.list","project.create","project.archive","project.delete":return s.projectCall(s.operationContext(auth),principal,method,p)
    case "session.discover":if s.imports==nil{return nil,errUnsupported};if len(p)!=0{return nil,errTerminalParams};rows,err:=s.imports.Discover(s.operationContext(auth),principal);return map[string]any{"candidates":rows},err
    case "session.import":if s.imports==nil{return nil,errUnsupported};if len(p)!=1||stringParam(p,"candidateId")==""{return nil,errTerminalParams};return s.imports.Import(s.operationContext(auth),principal,stringParam(p,"candidateId"))
    case "session.external.list":if s.external==nil{return nil,errUnsupported};return map[string]any{"targets":s.external.List(principal)},nil
    case "session.external.attach":if s.external==nil{return nil,errUnsupported};if len(p)!=1||stringParam(p,"targetId")==""{return nil,adapter.ErrExternalConfig};id,err:=s.external.Attach(s.operationContext(auth),principal,stringParam(p,"targetId"));return map[string]string{"sessionId":id},err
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
            title:=row.Name
            if title==""||title==row.ID{
                label:=project;if label==""{label=s.config.AgentType}
                id:=row.ID;if len(id)>8{id=id[:8]}
                title=label+" · "+id
            }
            result=append(result,map[string]any{"project":project,"id":row.ID,"name":row.Name,"title":title,"archived":row.Archived,"terminalAttached":count>0,"attachmentCount":count,"exclusive":exclusive,"controlAvailable":available&&!exclusive,"processState":state,"origin":origin})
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
    case "session.history":return s.historyCall(s.operationContext(auth),principal,p)
    case "session.rename":return empty,s.sessions.Rename(principal,stringParam(p,"sessionId"),stringParam(p,"name"))
    case "session.delete":return empty,s.sessions.Delete(principal,stringParam(p,"sessionId"))
    default:return nil,errUnsupported
    }
}
var errUnsupported=identity.ErrUnsupported
func safeError(err error)string{
    for _,known:=range []error{errExclusive,adapter.ErrTurnTransport,adapter.ErrTurnProtocol,adapter.ErrTurnProvider,adapter.ErrTurnIncomplete,adapter.ErrTurn,execution.ErrIsolation,adapter.ErrProfile,adapter.ErrBinding,adapter.ErrUncertain,adapter.ErrNative,errHistorySize,adapter.ErrHistory,adapter.ErrHistoryConfig,adapter.ErrHistorySource,adapter.ErrHistoryBusy,adapter.ErrImportUnsupported,adapter.ErrImportFailed,adapter.ErrImportDeleted,adapter.ErrImportConflict,adapter.ErrExternalConfig,adapter.ErrExternalIdentity,adapter.ErrExternalAuth,adapter.ErrExternalUnavailable,adapter.ErrExternalUnsupported,task.ErrA2AInput,task.ErrA2AContent,task.ErrA2ANotFound,task.ErrA2ATerminal,task.ErrA2ACancel,task.ErrA2APush,task.ErrA2AMethod,task.ErrDenied,task.ErrUnavailable,task.ErrRequest,task.ErrConflict,task.ErrLimit,identity.ErrInitialize,identity.ErrInitialized,identity.ErrAuthentication,identity.ErrRevoked,errProjectBusy,session.ErrProject,session.ErrProjectExists,session.ErrProjectPending,session.ErrProjectSessions,session.ErrNotFound,session.ErrArchived,errArchiveParams,session.ErrInvalidName,session.ErrLimit,errUnsupported,errTerminalParams,errBusy,terminal.ErrStale,terminal.ErrReadOnly,terminal.ErrCatalog,terminal.ErrInFlight,terminal.ErrDetached,terminal.ErrCursor,terminal.ErrRun,terminal.ErrMode,terminal.ErrConflict,terminal.ErrInput,terminal.ErrLimit,terminal.ErrDimensions,terminal.ErrNotFound}{if errors.Is(err,known){return known.Error()}}
    return "OPERATION_FAILED"
}
func validInitialize(p map[string]json.RawMessage)bool{return a2x.ValidInitialize(p)}
