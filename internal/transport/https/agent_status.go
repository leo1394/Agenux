package consumerhttp

import (
    "agenux-cli/internal/core"
    "bytes"
    "context"
    "encoding/json"
    "errors"
    "io"
    "net"
    "net/http"
    "os"
    "path/filepath"
    "sync"
    "syscall"
    "time"
)

const statusPath="/internal/v1/agents"

type agentReport struct{
    ID,Name,AgentType,InstanceID string
    Tags []string
    Draining bool
    Status *core.AgentStatus
}

type statusQuery struct{Refs []string}

func(q statusQuery)valid()bool{
    if len(q.Refs)>128{return false}
    for _,ref:=range q.Refs{if !nodeToken(ref){return false}}
    return true
}

func statusHandler(read func(context.Context,statusQuery)any)http.Handler{
    return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        w.Header().Set("Cache-Control","no-store")
        if r.Method!="POST"||r.URL.RequestURI()!=statusPath{w.WriteHeader(404);return}
        r.Body=http.MaxBytesReader(w,r.Body,16384)
        var q statusQuery
        if !parse(r,&q)||!q.valid(){w.WriteHeader(400);return}
        ctx,cancel:=context.WithTimeout(r.Context(),2*time.Second);defer cancel()
        data:=read(ctx,q)
        if data==nil{w.WriteHeader(503);return}
        reply(w,200,data)
    })
}

func workerStatus(service *core.TextService)http.Handler{
    return statusHandler(func(ctx context.Context,q statusQuery)any{
        status,err:=service.AgentStatus(ctx,q.Refs)
        if err!=nil{return nil}
        return status
    })
}

func(h *router)agentReports(ctx context.Context,q statusQuery)[]agentReport{
    data,_:=json.Marshal(q)
    reports:=make([]agentReport,len(h.cfg.Services))
    var wg sync.WaitGroup
    for i,s:=range h.cfg.Services{
        t:=h.byID[s.ID]
        reports[i]=agentReport{ID:s.ID,Name:s.Name,AgentType:s.AgentType,InstanceID:s.InstanceID,Tags:t.tags,Draining:s.Draining}
        wg.Add(1)
        go func(){
            defer wg.Done()
            req,_:=http.NewRequestWithContext(ctx,"POST","http://localhost"+statusPath,bytes.NewReader(data))
            req.Header.Set("Content-Type","application/json")
            resp,err:=t.transport.RoundTrip(req)
            if err!=nil{return}
            defer resp.Body.Close()
            if resp.StatusCode!=200{return}
            raw,err:=io.ReadAll(io.LimitReader(resp.Body,65537))
            var status core.AgentStatus
            if err!=nil||len(raw)>65536||json.Unmarshal(raw,&status)!=nil||status.Instance==""||status.Slots<1{return}
            reports[i].Status=&status
        }()
    }
    wg.Wait()
    return reports
}

// This listener is separate from both the public gateway and the Router's
// authority socket. Only the service owner may write its parent directory.
func listenStatus(path string)(net.Listener,error){
    dir:=filepath.Dir(path)
    st,err:=os.Lstat(dir)
    if err!=nil||!filepath.IsAbs(path)||filepath.Clean(path)!=path||!st.IsDir()||st.Mode().Perm()&0027!=0||st.Sys().(*syscall.Stat_t).Uid!=uint32(os.Getuid()){return nil,core.ErrConfig}
    lock,err:=os.Open(dir);if err!=nil{return nil,err}
    defer lock.Close()
    if err=syscall.Flock(int(lock.Fd()),syscall.LOCK_EX|syscall.LOCK_NB);err!=nil{return nil,err}
    if info,e:=os.Lstat(path);e==nil{
        if info.Mode()&os.ModeSocket==0||info.Sys().(*syscall.Stat_t).Uid!=uint32(os.Getuid()){return nil,core.ErrConfig}
        conn,e:=net.DialTimeout("unix",path,time.Second)
        if e==nil{conn.Close();return nil,core.ErrConfig}
        if !errors.Is(e,syscall.ECONNREFUSED){return nil,e}
        if err=os.Remove(path);err!=nil{return nil,err}
    }else if !os.IsNotExist(e){return nil,e}
    ln,err:=net.Listen("unix",path);if err!=nil{return nil,err}
    if err=os.Chmod(path,0660);err!=nil{ln.Close();return nil,err}
    return ln,nil
}

func openStatus(c Config,read func(context.Context,statusQuery)[]agentReport)(*http.Server,error){
    if c.AgentStatusSocket==""{return nil,nil}
    if c.AgentStatusSocket==c.IntrospectionSocket{return nil,core.ErrConfig}
    ln,err:=listenStatus(c.AgentStatusSocket);if err!=nil{return nil,err}
    handler:=statusHandler(func(ctx context.Context,q statusQuery)any{
        report:=map[string]any{"Issuer":c.Issuer,"Audience":c.Audience,"Agents":read(ctx,q)}
        if c.NodeID!=""{report["NodeID"]=c.NodeID}
        return report
    })
    server:=&http.Server{Handler:handler,ReadTimeout:3*time.Second,WriteTimeout:5*time.Second,IdleTimeout:5*time.Second,MaxHeaderBytes:4096}
    go server.Serve(ln)
    return server,nil
}

func DirectStatus(c Config,service *core.TextService)(*http.Server,error){
    if c.Route!=nil{return nil,core.ErrConfig}
    return openStatus(c,func(ctx context.Context,q statusQuery)[]agentReport{
        _,id,kind:=service.RouteBinding()
        status,err:=service.AgentStatus(ctx,q.Refs)
        report:=agentReport{ID:"direct",AgentType:kind,InstanceID:id}
        if err==nil{report.Status=&status;report.Name=status.Instance}
        return []agentReport{report}
    })
}
