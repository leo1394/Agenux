package main

import (
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "os"
    "net"
    "os/signal"
    "syscall"
    "golang.org/x/term"
)

type localAction struct{name,id,title string;control,exclusive bool}
func parseLocalAction(args []string)(localAction,error){
    usage:=errors.New("usage: agenux session new [--exclusive]|list|history ID|rename ID TITLE|attach ID [--control]|stop ID|discover|import CANDIDATE|external list|attach TARGET [--control]")
    if len(args)==0{return localAction{},usage};a:=localAction{name:args[0]};rest:=args[1:]
    if a.name=="external"{if len(rest)==0{return a,usage};a.name="external-"+rest[0];rest=rest[1:]}
    switch a.name{
    case "new":if len(rest)==1&&rest[0]=="--exclusive"{a.exclusive=true}else if len(rest)!=0{return a,usage}
    case "list","discover","external-list":if len(rest)!=0{return a,usage}
    case "history":if len(rest)!=1||rest[0]==""{return a,usage};a.id=rest[0]
    case "rename":if len(rest)!=2||rest[0]==""||rest[1]==""{return a,usage};a.id=rest[0];a.title=rest[1]
    case "attach","stop","import","external-attach":
        if len(rest)<1||rest[0]==""||len(rest)>2{return a,usage};a.id=rest[0]
        if len(rest)==2{if (a.name!="attach"&&a.name!="external-attach")||rest[1]!="--control"{return a,usage};a.control=true}
    default:return a,usage
    };return a,nil
}
func sessionCommand(args []string)error{return sessionUsing(args,localIngress)}
func sessionUsing(args []string,ingress func(string)(*net.UnixConn,error))error{
    action,e:=parseLocalAction(args);if e!=nil{return e};instance:=os.Getenv("AGENUX_INSTANCE");if instance==""{instance="default"};if !instanceNamePattern.MatchString(instance){return errors.New("invalid instance")}
    ctx,cancel:=signal.NotifyContext(context.Background(),syscall.SIGINT,syscall.SIGTERM,syscall.SIGHUP);defer cancel()
    peer,e:=ingress(instance);if e!=nil{return e};client:=newLocalRPC(ctx,peer);defer client.close()
    var init struct{MFARequired bool};if e=client.call("initialize",map[string]any{"version":1,"tools":[]any{}},&init);e!=nil{return e}
    if init.MFARequired{
        if e=privateMFATerminal(os.Stdin,os.Stderr);e!=nil{return e}
        state,e:=term.GetState(int(os.Stdin.Fd()));if e!=nil{return e}
        fmt.Fprintf(os.Stderr,"Instance %s MFA: ",instance)
        type answer struct{code []byte;err error};ready:=make(chan answer,1)
        go func(){code,err:=term.ReadPassword(int(os.Stdin.Fd()));ready<-answer{code,err}}()
        var value answer;select{case value=<-ready:case <-ctx.Done():term.Restore(int(os.Stdin.Fd()),state);return ctx.Err()};fmt.Fprintln(os.Stderr)
        if value.err!=nil{return value.err};e=client.call("auth.verify",map[string]string{"code":string(value.code)},nil);for i:=range value.code{value.code[i]=0};if e!=nil{return e}
    }
    var info struct{InstanceName string;Capabilities struct{TerminalMultiplex struct{Version int;ExclusiveSession bool;TakeoverPolicy string}}}
    if e=client.call("agent.info",map[string]any{},&info);e!=nil{return e};if info.InstanceName!=""&&info.InstanceName!=instance{return errors.New("Instance mismatch")}
    method:="";params:=map[string]any{}
    if action.name=="history"{return printSessionHistory(os.Stdout,action.id,client.call)}
    switch action.name{case "rename":method="session.rename";params["sessionId"]=action.id;params["name"]=action.title;case "list":method="session.list";case "discover":method="session.discover";case "import":method="session.import";params["candidateId"]=action.id;case "external-list":method="session.external.list";case "stop":method="session.stop";params["sessionId"]=action.id}
    if method!=""{var result json.RawMessage;if e=client.call(method,params,&result);e!=nil{return e};return json.NewEncoder(os.Stdout).Encode(result)}
    if !term.IsTerminal(int(os.Stdin.Fd()))||!term.IsTerminal(int(os.Stdout.Fd())){return errors.New("Interactive terminal required")}
    if info.Capabilities.TerminalMultiplex.Version!=1{return errors.New("Multiplex terminal capability required")}
    if action.name=="external-attach"{var result struct{SessionID string};if e=client.call("session.external.attach",map[string]string{"targetId":action.id},&result);e!=nil{return e};action.id=result.SessionID}
    var selected struct{SessionID string};method="session.resume";params=map[string]any{"sessionId":action.id};if action.name=="new"{method="session.open";params=map[string]any{}}
    if action.exclusive{if !info.Capabilities.TerminalMultiplex.ExclusiveSession{return errors.New("server does not support exclusive sessions")};params["exclusive"]=true}
    if e=client.call(method,params,&selected);e!=nil{return e};if selected.SessionID==""{return errLocalProtocol}
    cols,rows,e:=term.GetSize(int(os.Stdin.Fd()));if e!=nil{return e};mode:="view";if action.name=="new"||action.control{mode="control"}
    var opened localOpened
    _,noColor:=os.LookupEnv("NO_COLOR")
    terminalName:=os.Getenv("TERM");if terminalName==""{terminalName="xterm-256color"}
    if e=client.call("terminal.open",map[string]any{"sessionId":selected.SessionID,"cols":cols,"rows":rows,"mode":mode,"term":terminalName,"colorTerm":os.Getenv("COLORTERM"),"noColor":noColor},&opened);e!=nil{return e}
    if opened.AttachmentID==""||opened.RunID==""||(opened.Role!="view"&&opened.Role!="control"){return errLocalProtocol}
    defer client.send("terminal.detach",map[string]string{"sessionId":selected.SessionID,"attachmentId":opened.AttachmentID},0)
    if mode=="control"&&opened.Role!="control"{
        if policy:=info.Capabilities.TerminalMultiplex.TakeoverPolicy;policy!=""&&policy!="direct"{return errors.New("Direct takeover unavailable under this policy")}
        var changed struct{Epoch uint64;Role string};if e=client.call("terminal.control.acquire",map[string]any{"sessionId":selected.SessionID,"attachmentId":opened.AttachmentID,"expectedEpoch":opened.Epoch,"takeover":true},&changed);e!=nil{return e};opened.Epoch=changed.Epoch;opened.Role=changed.Role
    }
    return runLocalTerminal(client,selected.SessionID,opened)
}
