//go:build darwin || linux

package execution

import (
    "context"
    "encoding/json"
    "fmt"
    "io"
    "os"
    "path/filepath"
    "strconv"
    "strings"
    "syscall"
    "testing"
    "time"
)
func TestFixedTaskHelper(t *testing.T){
    marker:=-1;for i,arg:=range os.Args{if arg=="--fixed-task-fixture"{marker=i;break}};if marker<0{return}
    switch os.Args[marker+1]{
    case "pi","pi-auth","pi-invalid":
        var input map[string]json.RawMessage;if json.NewDecoder(os.Stdin).Decode(&input)!=nil{os.Exit(2)};var kind,message string;json.Unmarshal(input["type"],&kind);json.Unmarshal(input["message"],&message);if kind!="prompt"||!strings.HasPrefix(message,"Prepare a text report for this request."){os.Exit(3)}
        if os.Args[marker+1]=="pi-auth"{fmt.Println(`{"type":"response","success":false,"error":"No API key - synthetic detail must not escape"}`)
        }else if os.Args[marker+1]=="pi-invalid"{fmt.Println(`not json`)
        }else{fmt.Print(`{"type":"message_end","message":{"role":"assistant","model":"synthetic","content":[{"type":"text","text":"fixed report"}],"usage":{"input":4,"output":2},"stopReason":"stop"}}`+"\n");fmt.Println(`{"type":"agent_settled"}`)}
        for{time.Sleep(time.Second)}
    case "json":var r FixedTaskRequest;if json.NewDecoder(os.Stdin).Decode(&r)!=nil{os.Exit(2)};if os.Getenv("AGENUX_SYNTHETIC_INHERITED_SECRET")!=""{os.Exit(3)};fmt.Printf(`{"parts":[{"text":%q}],"usage":{"output":2}}`,r.Text)
    case "overflow":io.WriteString(os.Stderr,strings.Repeat("x",262145))
    case "invalid":fmt.Print(`{"parts":[{"text":"one","url":"https://example.invalid"}]}`)
    case "wait":
        path:=os.Args[marker+2]
        if os.WriteFile(path+".tmp",[]byte(strconv.Itoa(os.Getpid())),0600)!=nil||os.Rename(path+".tmp",path)!=nil{os.Exit(2)}
        for{time.Sleep(time.Second)}
    case "text":fmt.Print("synthetic text")
    };os.Exit(0)
}
func fixedFixture(t *testing.T,mode string)(FixedTaskProfile,*FixedTaskRequest){
    t.Helper();exe,err:=os.Executable();if err!=nil{t.Fatal(err)}
    profile:=FixedTaskProfile{Name:"report",Executable:exe,Args:[]string{"-test.run=^TestFixedTaskHelper$","--","--fixed-task-fixture",mode},Directory:t.TempDir(),Protocol:"json",TimeoutSeconds:5}
    request:=&FixedTaskRequest{Profile:"report",TaskID:"11111111-1111-4111-8111-111111111111",AttemptID:"22222222-2222-4222-8222-222222222222",Text:"fixed input"};return profile,request
}
func TestFixedTaskJSONAndNoEnvironmentInheritance(t *testing.T){
    t.Setenv("AGENUX_SYNTHETIC_INHERITED_SECRET","must-not-inherit")
    profile,request:=fixedFixture(t,"json");request.Text="$(not-a-command); literal"
    result:=runFixedTask(context.Background(),profile,[]string{"PATH=/usr/bin:/bin"},request,nil)
    if result.Status!="completed"||result.Artifact!=request.Text||string(result.Usage)!=`{"output":2}`{t.Fatal("structured data path failed",result.Status)}
    profile.Protocol="text";profile.Args[len(profile.Args)-1]="text";result=runFixedTask(context.Background(),profile,[]string{},request,nil)
    if result.Status!="completed"||result.Artifact!="synthetic text"{t.Fatal("fixed text failed")}
}
func TestFixedTaskBoundedAndMalformedOutput(t *testing.T){
    for _,mode:=range []string{"overflow","invalid"}{t.Run(mode,func(t *testing.T){profile,request:=fixedFixture(t,mode);result:=runFixedTask(context.Background(),profile,[]string{},request,nil);if result.Status!="failed"||result.Artifact!=""{t.Fatal("unsafe output published")}})}
}
func TestFixedTaskCancellationWaitsForChild(t *testing.T){
    profile,request:=fixedFixture(t,"wait");marker:=filepath.Join(t.TempDir(),"pid");profile.Args=append(profile.Args,marker)
    ctx,cancel:=context.WithCancel(context.Background());defer cancel();done:=make(chan fixedTaskReply,1);go func(){done<-runFixedTask(ctx,profile,[]string{},request,nil)}()
    pid:=0;until:=time.Now().Add(3*time.Second);for time.Now().Before(until){if raw,err:=os.ReadFile(marker);err==nil{pid,_=strconv.Atoi(string(raw));break};time.Sleep(10*time.Millisecond)};if pid==0{t.Fatal("child did not start")}
    cancel();select{case reply:=<-done:if reply.Status!="canceled"{t.Fatal(reply.Status)};case <-time.After(4*time.Second):t.Fatal("cancel did not finish")}
    if err:=syscall.Kill(pid,0);err!=syscall.ESRCH{t.Fatal("child not reaped",err)}
}
func TestFixedPolicyAndInputRestrictions(t *testing.T){
    profile,request:=fixedFixture(t,"json");doc:=isolationFixture();doc.Profiles[0].Tasks=[]FixedTaskProfile{profile}
    raw,_:=json.Marshal(doc);if _,err:=parseIsolation(raw);err!=nil{t.Fatal(err)}
    doc.Profiles[0].Tasks=append(doc.Profiles[0].Tasks,profile);raw,_=json.Marshal(doc);if _,err:=parseIsolation(raw);err!=ErrIsolation{t.Fatal("duplicate profile")}
    profile.Executable="relative";if validFixedProfile(profile){t.Fatal("relative executable accepted")}
    request.AttemptID="bad";if validFixedRequest(request){t.Fatal("attempt fence missing")}
}
