package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/consumerstats"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/session"
    "agenux-cli/internal/identity"
    "strconv"
    "context"
    "encoding/json"
    "io"
    "net/http"
    "os"
    "path/filepath"
    "strings"
    "sync/atomic"
    "testing"
    "time"
)

// Bubblewrap mounts the current executable at /worker. Give the opt-in
// integration test the same worker entry point as the static Agenux binary.
func TestMain(m *testing.M){
    if len(os.Args)==4&&os.Args[1]=="consumer"&&os.Args[2]=="codex-worker"{
        if execution.CodexWorker(os.Args[3])!=nil{os.Exit(1)}
        os.Exit(0)
    }
    os.Exit(m.Run())
}

type builderResponses struct{calls atomic.Int32}
func(b *builderResponses)RoundTrip(req *http.Request)(*http.Response,error){
    var input struct{Input json.RawMessage}
    if json.NewDecoder(req.Body).Decode(&input)!=nil{return nil,adapter.ErrCodexText}
    text:=string(input.Input)
    answer:="alpha-ok"
    switch b.calls.Add(1){
    case 1:
        if !strings.Contains(text,"alpha")||strings.Contains(text,"beta"){return nil,adapter.ErrCodexText}
        return localStream(`data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"function_call","call_id":"c1","name":"workspace_read","arguments":"{}","status":"completed"}]}}`),nil
    case 2:
        if !strings.Contains(text,"beta")||strings.Contains(text,"alpha"){return nil,adapter.ErrCodexText}
        answer="beta-ok"
    case 3:
        if !strings.Contains(text,"alpha-data")||strings.Contains(text,"beta"){return nil,adapter.ErrCodexText}
    default:return nil,adapter.ErrCodexText
    }
    return builderAnswer(answer)
}

func builderAnswer(answer string)(*http.Response,error){
    return localStream(strings.ReplaceAll(`event: response.created
data: {"type":"response.created","response":{"id":"resp_local","status":"in_progress","output":[]}}

event: response.output_item.added
data: {"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_local","role":"assistant","status":"in_progress","content":[]}}

event: response.output_text.delta
data: {"type":"response.output_text.delta","item_id":"msg_local","output_index":0,"content_index":0,"delta":"ANSWER"}

event: response.output_item.done
data: {"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_local","role":"assistant","status":"completed","content":[{"type":"output_text","text":"ANSWER","annotations":[]}]}}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp_local","status":"completed","output":[{"type":"message","id":"msg_local","role":"assistant","status":"completed","content":[{"type":"output_text","text":"ANSWER","annotations":[]}]}]}}`,"ANSWER",answer)),nil
}
func localStream(data string)*http.Response{
    return &http.Response{StatusCode:200,Header:http.Header{"Content-Type":{"text/event-stream"}},Body:io.NopCloser(strings.NewReader(data+"\n\n"))}
}

// Run with CGO_ENABLED=0 and a registered Codex instance. All model traffic
// terminates inside this test. No real credentials, workspaces or hosts.
func TestBuilderCodexSingleSlot(t *testing.T){
    instance:=os.Getenv("AGENUX_TEST_CODEX_INSTANCE")
    if instance==""{t.Skip("requires registered Linux Codex runtime")}
    root:=filepath.Join(t.TempDir(),"state")
    auth:=filepath.Join(t.TempDir(),"auth.json")
    if err:=os.WriteFile(auth,[]byte(`{"OPENAI_API_KEY":"synthetic"}`),0600);err!=nil{t.Fatal(err)}
    warm:=0
    if os.Getenv("AGENUX_TEST_WARM")=="1"{warm=1}
    before:=consumerstats.WarmHits.Load()
    b,err:=execution.NewTextBroker("resource",root,execution.TextRuntime{Instance:instance,CodexAuthFile:auth,Model:adapter.AstraBaseline,WarmWorkers:warm},1)
    if err!=nil{t.Fatal(err)}
    defer b.Close()
    if warm>0{
        until:=time.Now().Add(6*time.Second)
        for consumerstats.WarmIdle.Load()==0{
            if time.Now().After(until){t.Fatal("blank worker unavailable",consumerstats.WarmFailures.Load())}
            time.Sleep(10*time.Millisecond)
        }
    }
    peer:=&builderResponses{}
    previous:=http.DefaultTransport
    http.DefaultTransport=peer
    defer func(){http.DefaultTransport=previous}()
    g,err:=OpenTextService("resource",root,b,Limits{HTTPSSlotMode:SlotMultiplexed})
    if err!=nil{t.Fatal(err)}
    defer g.Close()
    a,other:=muxSubject("alice"),muxSubject("bob")
    id,err:=g.Create(a);if err!=nil{t.Fatal(err)}
    beta,err:=g.Create(other);if err!=nil{t.Fatal(err)}
    access:=ToolAccess{Client:"fixture",Grant:"grant",Thumb:"device",Granted:[]string{"builtin/workspace_read"},Scopes:[]string{"mcp:discover","mcp:invoke","workspace:read"}}
    binding,_:=session.NewMessageID()
    catalog:=&ToolBinding{ID:binding,Tools:[]adapter.HostTool{{Name:"workspace_read",Server:"builtin",Scope:"workspace:read",Schema:json.RawMessage(`{"type":"object"}`)}}}
    ctx,cancel:=context.WithTimeout(context.Background(),45*time.Second);defer cancel()
    mid,err:=g.SubmitShared(a,id,"key",[]attachment.Part{{Type:"text",Text:"alpha"}},muxCurrent,access,catalog)
    if err!=nil{t.Fatal(err)}
    var call string
    for call==""{
        changed,stop:=g.Watch(a,id)
        call=g.PendingTool(a,access,id,mid,binding)
        events,e:=g.Events(a,id,&TextCursor{})
        if e!=nil||len(events)>0{stop();t.Fatalf("first step failed events=%v calls=%d err=%v",events,peer.calls.Load(),e)}
        if call==""{select{case <-changed:case <-ctx.Done():stop();t.Fatal("host call timed out")}}
        stop()
    }
    if _,err=g.Submit(other,beta,"key","beta",muxCurrent);err!=nil{t.Fatal(err)}
    if events:=muxEventsWithin(t,g,other,beta,25*time.Second);len(events)!=2||events[0].Text!="beta-ok"{t.Fatal(events)}
    claim,err:=g.ToolAction(a,access,id,mid,binding,call,"claim","",nil);if err!=nil{t.Fatal(err)}
    for range 2{
        if _,err=g.ToolAction(a,access,id,mid,binding,call,"result",claim.(ToolClaim).Ticket,&ToolReply{Text:"alpha-data"});err!=nil{t.Fatal(err)}
    }
    if events:=muxEventsWithin(t,g,a,id,25*time.Second);len(events)!=2||events[0].Text!="alpha-ok"||peer.calls.Load()!=3{t.Fatal(events,peer.calls.Load())}
    if warm>0{
        hits:=consumerstats.WarmHits.Load()-before
        if hits<2{t.Fatal("workers not replenished",hits)}
        t.Log("single-use warm workers",hits)
    }
}

type isolatedInputs struct{calls atomic.Int32}
func(b *isolatedInputs)RoundTrip(req *http.Request)(*http.Response,error){
    var input struct{Input json.RawMessage}
    if json.NewDecoder(req.Body).Decode(&input)!=nil{return nil,adapter.ErrCodexText}
    text:=string(input.Input)
    n:=int(b.calls.Add(1))-1
    mine:="owner"+strconv.Itoa(n%4)
    for i:=range 4{
        if strings.Contains(text,"owner"+strconv.Itoa(i))!=(n%4==i){return nil,ErrConfig}
    }
    if !strings.Contains(text,"file-"+mine+"-"+strconv.Itoa(n))||
        strings.Count(text,"file-owner")!=1||strings.Contains(text,"reply-"+mine)!=(n>=4){return nil,ErrConfig}
    return builderAnswer("reply-"+mine+"-"+strconv.Itoa(n))
}

func TestBuilderWarmIsolation(t *testing.T){
    instance:=os.Getenv("AGENUX_TEST_CODEX_INSTANCE")
    if instance==""||os.Getenv("AGENUX_TEST_WARM")!="1"{t.Skip("explicit Linux pool test")}
    root:=filepath.Join(t.TempDir(),"state")
    auth:=filepath.Join(t.TempDir(),"auth.json")
    rotate:=func(){
        if err:=os.WriteFile(auth+".new",[]byte(`{"OPENAI_API_KEY":"synthetic"}`),0600);err!=nil{t.Fatal(err)}
        if err:=os.Rename(auth+".new",auth);err!=nil{t.Fatal(err)}
    }
    rotate()
    b,err:=execution.NewTextBroker("resource",root,execution.TextRuntime{Instance:instance,CodexAuthFile:auth,Model:adapter.AstraBaseline,WarmWorkers:2,InputMedia:[]string{"text/plain"}},2)
    if err!=nil{t.Fatal(err)}
    defer b.Close()
    previous:=http.DefaultTransport
    peer:=&isolatedInputs{}
    http.DefaultTransport=peer
    defer func(){http.DefaultTransport=previous}()
    g,err:=OpenTextService("resource",root,b,Limits{HTTPSSlotMode:SlotMultiplexed})
    if err!=nil{t.Fatal(err)}
    defer g.Close()
    var subjects [4]session.Manager
    var ids [4]string
    for i:=range subjects{
        subject:=identity.ConsumerSubject("issuer","tenant","app","owner"+strconv.Itoa(i),"resource","session:read session:create chat:send attachment:read attachment:upload",time.Now().Add(time.Hour))
        anon:=true
        subjects[i]=session.Bind(subject.WithClaimProof("client","key",&anon,time.Now().Unix()),identity.Consumer,"resource")
        ids[i],err=g.Create(subjects[i]);if err!=nil{t.Fatal(err)}
    }
    hits,misses:=consumerstats.WarmHits.Load(),consumerstats.WarmMisses.Load()
    for n:=range 8{
        i:=n%4
        m,id:=subjects[i],ids[i]
        if n==4{
            if consumerstats.WarmIdle.Load()!=2{t.Fatal("pool did not grow")}
            rotate()
        }
        key:=strconv.Itoa(n)
        data:="file-owner"+strconv.Itoa(i)+"-"+key
        file,err:=g.Upload(context.Background(),m,id,key,"text/plain",attachment.Digest([]byte(data)),strings.NewReader(data),muxCurrent)
        if err!=nil{t.Fatal(err)}
        if _,err=g.Attachments(subjects[(i+1)%4],id);err==nil{t.Fatal("foreign attachment")}
        parts:=[]attachment.Part{{Type:"text",Text:"owner"+strconv.Itoa(i)},{Type:"attachment",ID:file.ID}}
        if _,err=g.SubmitParts(m,id,key,parts,muxCurrent);err!=nil{t.Fatal(err)}
        if n>=4{
            // The session also contains a previous terminal event.
            deadline:=time.Now().Add(20*time.Second)
            for{
                ev,err:=g.Events(m,id,&TextCursor{});if err!=nil{t.Fatal(err)}
                if len(ev)>2&&ev[len(ev)-1].Kind!="delta"{break}
                if time.Now().After(deadline){t.Fatal("second turn timed out")}
                time.Sleep(20*time.Millisecond)
            }
        }
        events:=muxEventsWithin(t,g,m,id,20*time.Second)
        if len(events)!=2*(1+n/4)||events[len(events)-2].Text!="reply-owner"+strconv.Itoa(i)+"-"+key||events[len(events)-1].Kind!="done"{t.Fatal("event mismatch",n,len(events))}
        if _,err=g.Events(subjects[(i+1)%4],id,&TextCursor{});err==nil{t.Fatal("foreign history")}
    }
    hits,misses=consumerstats.WarmHits.Load()-hits,consumerstats.WarmMisses.Load()-misses
    if hits<5||misses<1||hits+misses!=8||peer.calls.Load()!=8{t.Fatal("invalid worker counts",hits,misses)}
    t.Log("four owners, eight turns, credential rotation, hits",hits,"cold",misses)
    if os.Getenv("AGENUX_TEST_DRAIN")=="1"{
        until:=time.Now().Add(36*time.Second)
        for consumerstats.WarmIdle.Load()>0{
            if time.Now().After(until){t.Fatal("idle pool not reclaimed")}
            time.Sleep(200*time.Millisecond)
        }
    }
}
