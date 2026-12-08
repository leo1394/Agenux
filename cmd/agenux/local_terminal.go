package main

import (
    "encoding/base64"
    "encoding/json"
    "errors"
    "fmt"
    "os"
    "os/signal"
    "syscall"
    "time"
    "golang.org/x/sys/unix"
    "golang.org/x/term"
)

type localOpened struct{AttachmentID,RunID,Role string;Epoch uint64;OutputGap bool}
type localFrame struct{SessionID,RunID,Data string;Seq uint64;Cols,Rows int}
type localScreen struct{sequence uint64;modes localModes;geometry string}
func (s *localScreen) display(frame localFrame,role string)error{
    if frame.Seq==0{return errLocalProtocol};if frame.Seq<=s.sequence{return nil}
    if frame.Seq>s.sequence+1{s.modes=localModes{};fmt.Fprint(os.Stderr,"\r\nOutput gap; screen may need refresh.\r\n")}
    if frame.Cols!=0||frame.Rows!=0{
        if frame.Cols<1||frame.Cols>4096||frame.Rows<1||frame.Rows>4096{return errLocalProtocol}
        cols,rows,e:=term.GetSize(int(os.Stdin.Fd()));if e!=nil{return e};key:=""
        if role=="view"&&(cols!=frame.Cols||rows!=frame.Rows){key=fmt.Sprintf("%d/%d/%d/%d",frame.Cols,frame.Rows,cols,rows);if key!=s.geometry{fmt.Fprintf(os.Stderr,"\r\nView requires %d columns x %d rows; resize your terminal for accurate display.\r\n",frame.Cols,frame.Rows)}};s.geometry=key
    }
    if len(frame.Data)>1398104{return errLocalProtocol};data,e:=base64.StdEncoding.Strict().DecodeString(frame.Data);if e!=nil||len(data)>1048576{return errLocalProtocol}
    if _,e=os.Stdout.Write(s.modes.feed(data));e!=nil{return e};s.sequence=frame.Seq;return nil
}
func runLocalTerminal(c *localRPC,sid string,opened localOpened)error{return runLocalTerminalInterval(c,sid,opened,time.Minute)}
func runLocalTerminalInterval(c *localRPC,sid string,opened localOpened,interval time.Duration)(result error){
    fd:=int(os.Stdin.Fd());original,e:=term.MakeRaw(fd);if e!=nil{return e};defer func(){result=errors.Join(result,term.Restore(fd,original))}()
    resize:=make(chan os.Signal,1);signal.Notify(resize,syscall.SIGWINCH);defer signal.Stop(resize)
    screen:=localScreen{};escape:=false;running:=true;needsResize:=true
    keepalive:=time.NewTicker(interval);defer keepalive.Stop()
    status:=func(){fmt.Fprintf(os.Stderr,"\r\n[Agenux] Control: %s; epoch=%d; h: status; q: detach; Esc: return\r\n",opened.Role,opened.Epoch)}
    fmt.Fprintf(os.Stderr,"\r\nSession %s (%s). Ctrl-]: local status/menu; then q: detach or Esc: return.\r\n",sid,opened.Role)
    if opened.OutputGap{fmt.Fprint(os.Stderr,"\r\nOutput replay has a gap; screen may need refresh.\r\n")}
    event:=func(packet map[string]json.RawMessage)error{
        var method string;if json.Unmarshal(packet["method"],&method)!=nil||len(packet["id"])>0{return errLocalProtocol}
        var scope struct{SessionID,RunID string};if json.Unmarshal(packet["params"],&scope)!=nil{return errLocalProtocol}
        if scope.SessionID!=sid||scope.RunID!=""&&scope.RunID!=opened.RunID{return nil}
        switch method{
        case "terminal.exit":running=false
        case "terminal.control.changed":
            var value struct{Epoch uint64;ControllerAttachmentID string};if json.Unmarshal(packet["params"],&value)!=nil{return errLocalProtocol}
            if value.Epoch<opened.Epoch{return nil};opened.Epoch=value.Epoch;role:="view";if value.ControllerAttachmentID==opened.AttachmentID{role="control"}
            if role!=opened.Role{opened.Role=role;status();needsResize=role=="control"}
        case "terminal.data":
            var frame localFrame;if json.Unmarshal(packet["params"],&frame)!=nil{return errLocalProtocol}
            if frame.Seq>screen.sequence+1{
                var replay struct{Frames []localFrame;OutputGap bool};if e:=c.call("terminal.read",map[string]any{"sessionId":sid,"attachmentId":opened.AttachmentID,"afterSeq":screen.sequence},&replay);e!=nil{return e}
                if len(replay.Frames)>4096{return errLocalProtocol};if replay.OutputGap{screen.modes=localModes{};fmt.Fprint(os.Stderr,"\r\nOutput replay has a gap; screen may need refresh.\r\n")};size:=0
                for _,v:=range replay.Frames{size+=len(v.Data);if size>1398104||v.RunID!=""&&v.RunID!=opened.RunID||v.SessionID!=""&&v.SessionID!=sid{return errLocalProtocol};if e:=screen.display(v,opened.Role);e!=nil{return e}}
            };return screen.display(frame,opened.Role)
        };return nil
    }
    for running{
        if c.ctx.Err()!=nil{return c.ctx.Err()}
        select{case <-keepalive.C:if e=c.call("agent.info",map[string]any{},nil);e!=nil{return e};default:}
        if needsResize{needsResize=false;if opened.Role=="control"{cols,rows,e:=term.GetSize(fd);if e!=nil{return e};if e=c.send("terminal.resize",map[string]any{"sessionId":sid,"attachmentId":opened.AttachmentID,"epoch":opened.Epoch,"cols":cols,"rows":rows},0);e!=nil{return e}}}
        for _,v:=range c.takePending(){if e=event(v);e!=nil{return e};if !running{break}};if !running{break}
        select{case <-resize:needsResize=true;continue;case packet:=<-c.incoming:if packet.err!=nil{return packet.err};if e=event(packet.value);e!=nil{return e};continue;default:}
        fds:=[]unix.PollFd{{Fd:int32(fd),Events:unix.POLLIN}};n,e:=unix.Poll(fds,50);if e==syscall.EINTR{continue};if e!=nil{return e};if n==0{continue}
        if fds[0].Revents&(unix.POLLERR|unix.POLLNVAL)!=0{return errors.New("Local terminal unavailable")}
        data:=make([]byte,4096);n,e=unix.Read(fd,data);if e!=nil{return e};if n==0{break};forward:=[]byte{}
        for _,b:=range data[:n]{
            if escape{escape=false;if b=='q'{running=false;break};if b=='h'||b==29{escape=true;status()};continue}
            if b==29{escape=true;status();continue};if opened.Role=="control"{forward=append(forward,b)}
        }
        if len(forward)>0{if e=c.send("terminal.input",map[string]any{"sessionId":sid,"attachmentId":opened.AttachmentID,"epoch":opened.Epoch,"data":base64.StdEncoding.EncodeToString(forward)},0);e!=nil{return e}}
    };return nil
}
