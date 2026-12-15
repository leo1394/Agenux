package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/task"
    "context"
    "encoding/json"
    "slices"
    "os/exec"
    "testing"
    "time"
)

func TestDelegatedNativeParity(t *testing.T){
    for _,agent:=range adapter.SystemTypes(){t.Run(agent,func(t *testing.T){
        s,p:=agentFixture(t,agent)
        d:=adapter.Lookup(agent)
        n:=adapter.Profile{Type:agent,Executable:"/opt/cli",DataRoot:"/var/agenux/data",Environment:[]string{"HOME=/var/agenux/home"}}
        if d.UsesBridge(){n.PiEntry="/opt/main.js";n.Bridge="/opt/bridge.ts"}
        if d.ConfigKey!=""{n.Environment=append(n.Environment,d.ConfigPath(n,p.ID))}
        socket,root:="/var/agenux/broker.sock","/var/agenux/run"
        if err:=s.wireExecutionProfiles(map[string]ExecutionProfile{p.ID:{UID:70001,Native:n}},socket,root);err!=nil{t.Fatal(err)}
        methods:=s.advertisedMethods()
        profile:=execution.IsolatedProfile{Principal:p.ID,Native:n,UID:70001,Home:"/var/agenux/home",TaskExecutor:&execution.TaskIdentity{Home:"/var/tasks",UID:70002,GID:70002,Username:"worker"},Tasks:[]execution.FixedTaskProfile{{Name:"super",Protocol:"native"}}}
        s.bindings=&nativeBindings{root:root,socket:socket,profiles:map[string]execution.IsolatedProfile{p.ID:profile},views:map[string]*Server{}}
        var err error
        s.tasks,err=task.NewWithProfiles(s.state,s.config.InstanceID,[]task.Profile{{Name:"super",Native:true},{Name:"report"}})
        if err!=nil{t.Fatal(err)}
        other,err:=s.sessions.Open(p);if err!=nil{t.Fatal(err)}
        grant,err:=s.tasks.Create(p,"actor","super",300,1);if err!=nil{t.Fatal(err)}
        report,err:=s.tasks.Create(p,"actor","report",300,1);if err!=nil{t.Fatal(err)}
        if _,err=s.bindNative(p,report.GrantID,report.Credential);err==nil{t.Fatal("report grant elevated")}
        if _,err=s.bindNative(p,grant.GrantID,report.Credential);err==nil{t.Fatal("wrong credential")}
        changed,err:=task.NewWithProfiles(s.state,s.config.InstanceID,[]task.Profile{{Name:"super"},{Name:"report",Native:true}})
        if err!=nil{t.Fatal(err)}
        if _,err=changed.BindNative(p,report.GrantID,report.Credential);err==nil{t.Fatal("old grant elevated by a profile change")}
        view,err:=s.bindNative(p,grant.GrantID,grant.Credential);if err!=nil{t.Fatal(err)}
        methods=append(methods,"tasks.submit","tasks.get","tasks.complete");slices.Sort(methods)
        got:=view.advertisedMethods();slices.Sort(got)
        if !slices.Equal(methods,got){t.Fatal("adapter methods diverged",methods,view.advertisedMethods())}
        if _,err=view.grant.authorize(s.config,p,identity.ManageGrants);err==nil{t.Fatal("nested delegation")}
        // Use a real local PTY, without model credentials or a root broker.
        view.terminals.launch=func(ctx context.Context,owner identity.Principal,sid string,cols,rows int,catalog string)(*execution.Managed,error){
            if owner.ID!=grant.GrantID||owner.UID!=profile.TaskExecutor.UID||!identity.ValidPrincipalID(sid){return nil,execution.ErrIsolation}
            cmd:=exec.Command("/bin/cat");cmd.Dir=t.TempDir();cmd.Env=[]string{"TERM=xterm-256color"}
            child,e:=execution.StartLocalPTY(cmd,cols,rows);if e!=nil{return nil,e}
            job,e:=execution.Manage(child,catalog);if e!=nil{child.Stop();child.Wait();return nil,e}
            job.Ready();return job,nil
        }
        started,release:=make(chan struct{}),make(chan struct{})
        if view.nativeTurn!=nil{stubNativeTask(view,started,release)}
        peer,done:=connect(t,s,context.Background());c:=rpc(peer)
        first:=time.Now();if view.nativeTurn!=nil{first=first.Add(-30*time.Second)}
        authenticated(t,c,first)
        bind:=map[string]string{"method":"agent.bind","grantId":grant.GrantID,"credential":grant.Credential}
        methods=view.advertisedMethods()
        var info struct{Type string;Principal struct{ID string};Methods []string}
        if json.Unmarshal(c.call(t,"delegated.call",bind)["result"],&info)!=nil||info.Type!=agent||info.Principal.ID!=grant.GrantID||!slices.Equal(info.Methods,methods){t.Fatal("delegated discovery")}
        if len(c.call(t,"session.resume",map[string]string{"sessionId":other})["error"])==0{t.Fatal("personal session exposed")}
        var opened struct{SessionID,RecoveryToken string}
        if json.Unmarshal(c.call(t,"session.open",map[string]bool{"exclusive":true})["result"],&opened)!=nil||opened.SessionID==""{t.Fatal("open delegated session")}
        if _,err=s.sessions.Find(p,opened.SessionID);err==nil{t.Fatal("owner namespace accidentally shared")}
        if c.call(t,"tasks.submit",map[string]string{"sessionId":other,"text":"refuse","idempotencyKey":"private"})["error"]==nil{t.Fatal("foreign task")}
        if view.nativeTurn!=nil{
            testNativeTurnTask(t,c,started,release,opened.SessionID,func()*rpcClient{
                peer.Close();<-done
                peer,done=connect(t,s,context.Background());c=rpc(peer);authenticated(t,c,time.Now())
                if c.call(t,"delegated.call",bind)["error"]!=nil{t.Fatal("rebind in-flight turn")}
                sid,token:=opened.SessionID,opened.RecoveryToken
                recover:=map[string]string{"sessionId":sid,"recoveryToken":token}
                if json.Unmarshal(c.call(t,"session.recover",recover)["result"],&opened)!=nil||opened.SessionID!=sid||opened.RecoveryToken==token{t.Fatal("recover in-flight turn")}
                return c
            })
            view.wg.Wait()
        }
        open:=map[string]any{"sessionId":opened.SessionID,"mode":"control","cols":80,"rows":24}
        var attached struct{Role,AttachmentID,RunID string;Epoch uint64}
        if json.Unmarshal(c.call(t,"terminal.open",open)["result"],&attached)!=nil||attached.Role!="control"{t.Fatal("control")}
        submit:=map[string]string{"sessionId":opened.SessionID,"runId":attached.RunID,"idempotencyKey":"work-1","text":"observe build"}
        var work struct{TaskID,State,SessionID string}
        if json.Unmarshal(c.call(t,"tasks.submit",submit)["result"],&work)!=nil||work.State!="working"||work.SessionID!=opened.SessionID{t.Fatal("terminal binding")}
        if c.call(t,"terminal.input",map[string]any{"sessionId":opened.SessionID,"attachmentId":attached.AttachmentID,"epoch":attached.Epoch,"data":"eAo="})["error"]!=nil{t.Fatal("input")}
        peer.Close();<-done
        peer,done=connect(t,s,context.Background());c=rpc(peer);authenticated(t,c,time.Now().Add(30*time.Second))
        if c.call(t,"delegated.call",bind)["error"]!=nil{t.Fatal("rebind")}
        recover:=map[string]string{"sessionId":opened.SessionID,"recoveryToken":opened.RecoveryToken}
        if c.call(t,"session.recover",recover)["error"]!=nil{t.Fatal("recovery")}
        run:=attached.RunID
        if json.Unmarshal(c.call(t,"terminal.open",open)["result"],&attached)!=nil||attached.RunID!=run||attached.Role!="control"{t.Fatal("run changed")}
        var replay struct{TaskID string}
        if json.Unmarshal(c.call(t,"tasks.submit",submit)["result"],&replay)!=nil||replay.TaskID!=work.TaskID{t.Fatal("lost binding on reconnect")}
        complete:=map[string]string{"sessionId":opened.SessionID,"runId":run,"taskId":work.TaskID,"artifact":"done"}
        if json.Unmarshal(c.call(t,"tasks.complete",complete)["result"],&work)!=nil||work.State!="completed"{t.Fatal("terminal completion")}
        stored,err:=s.tasks.DelegatedGet(p,grant.GrantID,grant.Credential,work.TaskID)
        if err!=nil||stored.Artifact!="done"||stored.ContextID!=opened.SessionID||len(stored.Events)!=3{t.Fatal("durable result",err)}
        view.terminals.mu.Lock()
        job:=view.terminals.jobs[grant.GrantID+":"+opened.SessionID]
        if view.canStartLocked(){t.Error("grant exceeds concurrency limit")}
        view.terminals.mu.Unlock()
        if err=s.tasks.Revoke(p,grant.GrantID);err!=nil{t.Fatal(err)}
        if _,err=view.grant.authorize(s.config,p,identity.NativeAccess);err==nil{t.Fatal("stale grant")}
        s.revokeNative(grant.GrantID)
        select{case <-job.Done():case <-time.After(6*time.Second):t.Fatal("revoked PTY still active")}
        select{case <-done:case <-time.After(3*time.Second):t.Fatal("connection remained open")}
    })}
}

func TestNativeBindFailureClosesPersonalScope(t *testing.T){
    s,_:=agentFixture(t,"codex")
    s.bindings=&nativeBindings{views:map[string]*Server{}}
    if err:=s.wireIsolatedTasks([]task.Profile{{Name:"super",Native:true}},"/opt/broker.sock");err!=nil{t.Fatal(err)}
    caps:=s.capabilities()
    if caps["delegatedNative"]!=true||caps["delegatedBackground"]!=nil||s.taskWorkerDone!=nil{t.Fatal("unexpected background worker")}
    peer,done:=connect(t,s,context.Background());c:=rpc(peer);authenticated(t,c,time.Now())
    if c.call(t,"delegated.call",map[string]string{"method":"agent.bind","grantId":"wrong","credential":"wrong"})["error"]==nil{t.Fatal("invalid binding accepted")}
    if c.call(t,"session.open",map[string]any{})["error"]==nil{t.Fatal("personal execution after failed binding")}
    peer.Close();<-done
}

func testNativeTurnTask(t *testing.T,c *rpcClient,started,release chan struct{},sid string,reconnect func()*rpcClient){
    t.Helper()
    submit:=map[string]string{"sessionId":sid,"idempotencyKey":"auto","text":"inspect"}
    var item struct{State,TaskID string;Artifact *struct{Text string}}
    if json.Unmarshal(c.call(t,"tasks.submit",submit)["result"],&item)!=nil||item.State!="working"{t.Fatal("native turn admission")}
    select{case <-started:case <-time.After(2*time.Second):t.Fatal("turn did not start")}
    id:=item.TaskID
    c=reconnect()
    if json.Unmarshal(c.call(t,"tasks.submit",submit)["result"],&item)!=nil||item.TaskID!=id{t.Fatal("duplicate turn")}
    close(release)
    deadline:=time.Now().Add(2*time.Second)
    for time.Now().Before(deadline){
        if json.Unmarshal(c.call(t,"tasks.get",map[string]string{"taskId":id})["result"],&item)!=nil{t.Fatal("read turn")}
        if item.State=="completed"&&item.Artifact!=nil&&item.Artifact.Text=="answer"{return}
        time.Sleep(time.Millisecond)
    }
    t.Fatal("no native turn result",item.State)
}

func stubNativeTask(view *Server,started,release chan struct{}){
    view.nativeTurn=func(ctx context.Context,p identity.Principal,id string,req adapter.TurnRequest,_ func(context.Context,execution.ToolRequest)(execution.ToolResult,error),_ func(string,string)error)(adapter.TurnResult,error){
        close(started)
        select{case <-release:case <-ctx.Done():return adapter.TurnResult{},ctx.Err()}
        if p.ID!=view.grant.ID||id==""||req.Text!="inspect"{return adapter.TurnResult{},task.ErrDenied}
        return adapter.TurnResult{Text:"answer"},nil
    }
}
