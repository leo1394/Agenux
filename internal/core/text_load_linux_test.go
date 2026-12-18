package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "context"
    "encoding/json"
    "fmt"
    "net/http"
    "os"
    "path/filepath"
    "regexp"
    "slices"
    "strings"
    "sync"
    "testing"
    "time"
)

var loadLabel=regexp.MustCompile("fixture-[0-9]{3}")
var loadFile=regexp.MustCompile("doc-fixture-[0-9]{3}-[0-9]+")

type loadModel struct{
    mu sync.Mutex
    rounds map[string]int
    sent map[string]time.Time
    first []int64
}

func(m *loadModel)RoundTrip(req *http.Request)(*http.Response,error){
    var data struct{Input json.RawMessage}
    if json.NewDecoder(req.Body).Decode(&data)!=nil{return nil,ErrConfig}
    text:=string(data.Input)
    labels:=loadLabel.FindAllString(text,-1)
    if len(labels)==0{return nil,ErrConfig}
    who:=labels[0]
    for _,id:=range labels{if id!=who{return nil,ErrConfig}}
    m.mu.Lock();defer m.mu.Unlock()
    round:=m.rounds[who]
    key:=fmt.Sprintf("%s-%d",who,round)
    if m.sent[key].IsZero()||!slices.Equal(loadFile.FindAllString(text,-1),[]string{"doc-"+key})||
        strings.Count(text,"answer-fixture-")!=round{return nil,ErrConfig}
    m.first=append(m.first,time.Since(m.sent[key]).Milliseconds())
    m.rounds[who]++
    return builderAnswer("answer-"+key)
}

func loadSummary(t *testing.T,name string,samples []int64){
    slices.Sort(samples)
    p:=func(q int)int64{return samples[(len(samples)*q+99)/100-1]}
    t.Logf("%s samples=%d p50_ms=%d p95_ms=%d p99_ms=%d",name,len(samples),p(50),p(95),p(99))
}

// Exercise four independent, real CLI sandboxes against a local model. Both
// modes use exactly the same 16 owners, requests and order of submission.
func TestBuilderConcurrentWorkers(t *testing.T){
    if os.Getenv("AGENUX_TEST_LOAD")!="1"{t.Skip("explicit Builder load")}
    const owners,rounds,slots=16,3,4
    warm:=0
    if os.Getenv("AGENUX_TEST_WARM")=="1"{warm=slots}
    dir:=t.TempDir()
    root,auth:=filepath.Join(dir,"state"),filepath.Join(dir,"auth.json")
    if err:=os.WriteFile(auth,[]byte(`{"OPENAI_API_KEY":"synthetic"}`),0600);err!=nil{t.Fatal(err)}
    b,err:=execution.NewTextBroker("resource",root,execution.TextRuntime{Instance:"codex-main",CodexAuthFile:auth,Model:adapter.AstraBaseline,WarmWorkers:warm,InputMedia:[]string{"text/plain"}},slots)
    if err!=nil{t.Fatal(err)}
    defer b.Close()
    peer:=&loadModel{rounds:map[string]int{},sent:map[string]time.Time{}}
    old:=http.DefaultTransport
    http.DefaultTransport=peer
    defer func(){http.DefaultTransport=old}()
    g,err:=OpenTextService("resource",root,b,Limits{HTTPSSlotMode:SlotMultiplexed,Scheduler:&Schedule{MaxPending:64,MaxPendingBytes:128<<20,QueueSeconds:120}})
    if err!=nil{t.Fatal(err)}
    defer g.Close()
    var subjects [owners]session.Manager
    var ids [owners]string
    for i:=range owners{
        sub:=identity.ConsumerSubject("issuer",fmt.Sprintf("tenant%d",i%4),"app",fmt.Sprintf("fixture-%03d",i),"resource","session:read session:create chat:send attachment:read attachment:upload",time.Now().Add(time.Hour))
        anon:=true
        subjects[i]=session.Bind(sub.WithClaimProof("client","key",&anon,time.Now().Unix()),identity.Consumer,"resource")
        ids[i],err=g.Create(subjects[i]);if err!=nil{t.Fatal(err)}
    }
    start:=time.Now()
    var done []int64
    for r:=range rounds{
        var wg sync.WaitGroup
        var mu sync.Mutex
        // File transfer has its own four-transfer admission limit.
        // Stage inputs first to measure the full burst of message submits.
        var files [owners]attachment.Metadata
        for i:=range owners{
            key:=fmt.Sprintf("fixture-%03d-%d",i,r)
            data:="doc-"+key
            files[i],err=g.Upload(context.Background(),subjects[i],ids[i],key,"text/plain",attachment.Digest([]byte(data)),strings.NewReader(data),muxCurrent)
            if err!=nil{t.Fatal("upload",i,err)}
        }
        for i:=range owners{
            wg.Add(1)
            go func(){
                defer wg.Done()
                m,id:=subjects[i],ids[i]
                key:=fmt.Sprintf("fixture-%03d-%d",i,r)
                file:=files[i]
                var e error
                other:=subjects[(i+1)%owners]
                if _,e=g.Attachments(other,id);e==nil{t.Error("foreign file");return}
                if _,e=g.Events(other,id,&TextCursor{});e==nil{t.Error("foreign history");return}
                parts:=[]attachment.Part{{Type:"text",Text:key},{Type:"attachment",ID:file.ID}}
                sent:=time.Now()
                peer.mu.Lock();peer.sent[key]=sent;peer.mu.Unlock()
                if _,e=g.SubmitParts(m,id,key,parts,muxCurrent);e!=nil{t.Error("submit",i,e);return}
                timeout:=time.After(125*time.Second)
                for{
                    changed,stop:=g.Watch(m,id)
                    ev,e:=g.Events(m,id,&TextCursor{})
                    if e!=nil{stop();t.Error("events",i,e);return}
                    if len(ev)>r*2&&ev[len(ev)-1].Kind!="delta"{
                        stop()
                        if len(ev)!=2*(r+1)||ev[len(ev)-1].Kind!="done"||ev[len(ev)-2].Text!="answer-"+key{t.Error("wrong terminal",r,i,len(ev));return}
                        mu.Lock();done=append(done,time.Since(sent).Milliseconds());mu.Unlock()
                        break
                    }
                    select{case <-changed:stop();case <-timeout:stop();t.Error("timeout",i);return}
                }
            }()
        }
        wg.Wait()
        if t.Failed(){return}
        t.Logf("round=%d completed=%d",r,len(done))
    }
    peer.mu.Lock();defer peer.mu.Unlock()
    if len(done)!=owners*rounds||len(peer.first)!=len(done){t.Fatal("model call count")}
    var pending int
    if e:=g.db.QueryRow("select count(*) from tasks").Scan(&pending);e!=nil||pending!=0{t.Fatal("retained jobs")}
    t.Logf("warm=%d elapsed=%.3fs throughput=%.3f/s",warm,time.Since(start).Seconds(),float64(len(done))/time.Since(start).Seconds())
    loadSummary(t,"submit_to_model",peer.first)
    loadSummary(t,"submit_to_done",done)
}
