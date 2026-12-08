package main

import (
    "bufio"
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "os/signal"
    "path/filepath"
    "regexp"
    "strings"
    "syscall"
    "time"
)

type packet struct {
    ID json.RawMessage `json:"id"`
    Method string `json:"method"`
    Params json.RawMessage `json:"params"`
    Result json.RawMessage `json:"result"`
    Error *struct{Code int `json:"code"`} `json:"error"`
}

func worker()error{
    var m manifest
    if err:=json.Unmarshal([]byte(os.Getenv("AGENUX_LAUNCH_CONFIG")),&m);err!=nil{return err}
    cwd,err:=os.Getwd();if err!=nil{return err}
    prompt,err:=io.ReadAll(io.LimitReader(os.Stdin,262145));if err!=nil||len(prompt)>262144{return errors.New("invalid prompt")}
    return executeACP(m,cwd,prompt,os.Stdout,false)
}
func executeACP(m manifest,cwd string,prompt []byte,out io.Writer,isolatedTask bool)error{
    parent,stop:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM);defer stop()
    ctx,cancel:=context.WithTimeout(parent,5*time.Minute);defer cancel()
    command,args:=m.Executable,m.Args
    if m.Sandbox=="docker"{
        privateDir,err:=os.MkdirTemp("","agenux-container-");if err!=nil{return err}
        defer os.RemoveAll(privateDir)
        cidPath:=filepath.Join(privateDir,"cid")
        defer func(){
            data,err:=os.ReadFile(cidPath);if err!=nil{return}
            cid:=strings.TrimSpace(string(data));if !regexp.MustCompile("^[0-9a-f]{64}$").MatchString(cid){return}
            cleanup,done:=context.WithTimeout(context.Background(),10*time.Second);defer done()
            _=exec.CommandContext(cleanup,"docker","rm","--force",cid).Run()
        }()
        work:=cwd;cwd="/workspace"
        a:=[]string{"run","--cidfile",cidPath,"--rm","-i","--read-only","--cap-drop=ALL","--security-opt=no-new-privileges","--network",m.Network,"--tmpfs","/tmp:rw,nosuid,nodev","-e","HOME=/tmp","--user",fmt.Sprintf("%d:%d",os.Getuid(),os.Getgid()),"-v",work+":/workspace","-w",cwd,"--entrypoint",command}
        for _,key:=range m.Secrets{a=append(a,"-e",key)}
        args=append(append(a,m.Image),args...);command="docker"
    }
    proc:=exec.CommandContext(ctx,command,args...)
    proc.SysProcAttr=&syscall.SysProcAttr{Setpgid:!isolatedTask}
    proc.Cancel=func()error{if isolatedTask{return proc.Process.Kill()};return syscall.Kill(-proc.Process.Pid,syscall.SIGKILL)}
    in,err:=proc.StdinPipe();if err!=nil{return err}
    output,err:=proc.StdoutPipe();if err!=nil{return err}
    if err=proc.Start();err!=nil{return err}
    defer func(){in.Close();cancel();_=proc.Wait()}()
    enc:=json.NewEncoder(in)
    lines:=bufio.NewScanner(output);lines.Buffer(make([]byte,8192),2<<20)
    var text strings.Builder
    session:=""
    call:=func(id int,method string,params any)(json.RawMessage,error){
        if err:=enc.Encode(map[string]any{"jsonrpc":"2.0","id":id,"method":method,"params":params});err!=nil{return nil,err}
        for lines.Scan(){
            var p packet
            if err:=json.Unmarshal(lines.Bytes(),&p);err!=nil{return nil,errors.New("invalid ACP frame")}
            if p.Method==""{
                if string(p.ID)!=fmt.Sprint(id){return nil,errors.New("unexpected ACP response")}
                if p.Error!=nil{
                    code:="UNKNOWN";if p.Error.Code== -32000{code="PROVIDER_AUTH_REQUIRED"}
                    return nil,errors.New(code)
                }
                return p.Result,nil
            }
            if len(p.ID)>0{
                reply:=map[string]any{"jsonrpc":"2.0","id":p.ID}
                if p.Method=="session/request_permission"{reply["result"]=map[string]any{"outcome":map[string]string{"outcome":"cancelled"}}}else{reply["error"]=map[string]any{"code":-32601,"message":"Client capability unavailable"}}
                if err:=enc.Encode(reply);err!=nil{return nil,err}
            }else if p.Method=="session/update"{
                var u struct{SessionID string `json:"sessionId"`;Update struct{Kind string `json:"sessionUpdate"`;Content struct{Type,Text string}}}
                if json.Unmarshal(p.Params,&u)!=nil{return nil,errors.New("invalid ACP update")}
                if session!=""&&u.SessionID==session&&u.Update.Kind=="agent_message_chunk"&&u.Update.Content.Type=="text" {
                    if text.Len()+len(u.Update.Content.Text)>262144{return nil,errors.New("ACP output limit")}
                    text.WriteString(u.Update.Content.Text)
                }
            }
        }
        return nil,errors.New("ACP worker interrupted")
    }
    response,err:=call(1,"initialize",map[string]any{"protocolVersion":1,"clientCapabilities":map[string]any{}});if err!=nil{return err}
    var version struct{ProtocolVersion int}
    if json.Unmarshal(response,&version)!=nil||version.ProtocolVersion!=1{return errors.New("unsupported ACP version")}
    response,err=call(2,"session/new",map[string]any{"cwd":cwd,"mcpServers":[]string{}});if err!=nil{return err}
    var created struct{SessionID string `json:"sessionId"`}
    if json.Unmarshal(response,&created)!=nil||created.SessionID==""{return errors.New("missing ACP session")}
    session=created.SessionID
    response,err=call(3,"session/prompt",map[string]any{"sessionId":session,"prompt":[]any{map[string]string{"type":"text","text":string(prompt)}}});if err!=nil{return err}
    var turn struct{StopReason string `json:"stopReason"`;Usage json.RawMessage `json:"usage"`}
    if json.Unmarshal(response,&turn)!=nil{return errors.New("invalid ACP turn")}
    if turn.StopReason!="end_turn"||text.Len()==0{
        if len(turn.Usage)>0{_=json.NewEncoder(out).Encode(map[string]any{"usage":turn.Usage})}
        return errors.New("ACP turn incomplete")
    }
    return json.NewEncoder(out).Encode(map[string]any{"text":text.String(),"usage":turn.Usage,"model":nil})
}
