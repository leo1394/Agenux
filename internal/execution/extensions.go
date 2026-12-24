//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/platform"
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/extension"
    "bufio"
    "bytes"
    "context"
    "encoding/binary"
    "encoding/json"
    "io"
    "net"
    "os"
    "os/exec"
    "reflect"
    "strings"
    "syscall"
    "time"
)
type ExtensionRequest = adapter.ExtensionRequest
type extensionWorker struct{Request ExtensionRequest;Profile adapter.Profile;Home string;SSHLogin bool}
type extensionReply struct{Result json.RawMessage `json:"result,omitempty"`;Error string `json:"error,omitempty"`}
func PluginConfig(n adapter.Profile)string{
    key:=map[string]string{"pi":"PI_CODING_AGENT_DIR=","codex":"CODEX_HOME="}[n.Type]
    if key!=""{for _,entry:=range n.Environment{if v,ok:=strings.CutPrefix(entry,key);ok{return v}}}
    return ""
}

func skillLocation(home string,n adapter.Profile)(string,string){
    if n.Type=="opencode"{
        for _,entry:=range n.Environment{if dir,ok:=strings.CutPrefix(entry,"XDG_CONFIG_HOME=");ok{return dir,"opencode-xdg"}}
    }
    return home,n.Type
}

func(p *IsolatedPolicy)SkillLocation(principal string)(string,string,error){
    return p.pluginLocation(principal,0)
}

// Only a local administrator managing their own login may target that home.
// Remote extensions always use SkillLocation and retain the stricter policy.
func(p *IsolatedPolicy)AdminPluginLocation(principal string,uid uint32)(string,string,error){
    if os.Geteuid()!=0||uid==0{return "","",ErrIsolation}
    return p.pluginLocation(principal,uid)
}

func loginPluginAllowed(profile IsolatedProfile,dir string,uid uint32)bool{
    return !profile.SSHLogin||dir!=profile.Home||uid!=0&&profile.UID==uid
}

func(p *IsolatedPolicy)pluginLocation(principal string,uid uint32)(string,string,error){
    profile,ok:=p.profiles[principal]
    if !ok||!adapter.Lookup(profile.Native.Type).Skills||profile.validateHome()!=nil{return "","",ErrIsolation}
    dir,kind:=skillLocation(profile.Home,profile.Native)
    if !loginPluginAllowed(profile,dir,uid){return "","",ErrIsolation}
    if (kind=="opencode-xdg"||PluginConfig(profile.Native)!="")&&prepareNativeConfig(profile)!=nil{return "","",ErrIsolation}
    return dir,kind,nil
}

func validExtension(r *ExtensionRequest)bool{if r==nil{return false};if strings.HasPrefix(r.Method,"plugins."){return r.ValidPlugin()};if r.Type!=""{return false};switch r.Method{case "skill.search":return r.Query!=""&&len(r.Query)<=512&&r.Name==""&&r.Source=="";case "skill.install":return r.Query==""&&len(r.Name)>0&&len(r.Name)<=64&&len(r.Source)>0&&len(r.Source)<=140;case "composer.catalog":return r.Query==""&&r.Name==""&&r.Source==""};return false}
// RunExtensionWorker is always entered after dropping the execution identity.
func RunExtensionWorker(input io.Reader,output io.Writer)error{
    if os.Geteuid()==0{return ErrIsolation};var spec extensionWorker;decoder:=json.NewDecoder(io.LimitReader(input,65537));decoder.DisallowUnknownFields();if decoder.Decode(&spec)!=nil||decoder.Decode(new(any))!=io.EOF||!validExtension(&spec.Request)||!adapter.Lookup(spec.Profile.Type).Skills||validateExecutionHome(spec.Home,uint32(os.Geteuid()),spec.SSHLogin)!=nil{return ErrIsolation}
    ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel();var result any;var err error
    switch spec.Request.Method{
    case "plugins.search":
        var skills []extension.Skill
        skills,err=extension.Search(ctx,spec.Request.Query,extension.Fetch)
        matches:=[]map[string]string{}
        for _,skill:=range skills{matches=append(matches,map[string]string{"type":"skill","name":skill.Name,"source":skill.Source})}
        result=map[string]any{"plugins":matches}
    case "plugins.list","plugins.info","plugins.install","plugins.update","plugins.remove","plugins.enable","plugins.disable":
        dir,kind:=skillLocation(spec.Home,spec.Profile)
        if spec.SSHLogin&&dir==spec.Home{return ErrIsolation}
        req:=extension.Request{Action:strings.TrimPrefix(spec.Request.Method,"plugins."),Name:spec.Request.Name,Source:spec.Request.Source,Type:spec.Request.Type}
        if req.Action!="list"&&req.Action!="info"{req.Type="skill"}
        var rows []extension.Plugin
        rows,err=extension.Plugins(ctx,dir,kind,PluginConfig(spec.Profile),req,extension.Fetch)
        result=map[string]any{"plugins":rows}
    case "skill.search":
        var rows []extension.Skill;rows,err=extension.Search(ctx,spec.Request.Query,extension.Fetch);result=map[string]any{"skills":rows}
    case "skill.install":
        dir,kind:=skillLocation(spec.Home,spec.Profile)
        if spec.SSHLogin&&dir==spec.Home{return ErrIsolation}
        _,err=extension.Manage(ctx,dir,kind,extension.Request{Action:"install",Name:spec.Request.Name,Source:spec.Request.Source},extension.Fetch)
        result=map[string]string{"name":spec.Request.Name}
    case "composer.catalog":
        if !adapter.Lookup(spec.Profile.Type).UsesBridge(){return ErrIsolation}
        result,err=piComposer(ctx,spec.Profile,spec.Home)
    }
    reply:=extensionReply{};if err!=nil{reply.Error="NATIVE_EXTENSION_UNAVAILABLE"}else{reply.Result,err=json.Marshal(result);if err!=nil||len(reply.Result)>524288{return ErrIsolation}};return json.NewEncoder(output).Encode(reply)
}
func piComposer(parent context.Context,profile adapter.Profile,home string)(any,error){
    skills,err:=extension.Installed(home);if err!=nil{return nil,err};ctx,cancel:=context.WithTimeout(parent,15*time.Second);defer cancel()
    args:=adapter.PiComposerArgs(profile.PiEntry,skills)
    command:=exec.CommandContext(ctx,profile.Executable,args...);command.Dir=home;command.Env=append([]string{},profile.Environment...);command.WaitDelay=time.Second;command.Stderr=io.Discard
    stdout,err:=command.StdoutPipe();if err!=nil{return nil,err};stdin,err:=command.StdinPipe();if err!=nil{stdout.Close();return nil,err};if err=command.Start();err!=nil{stdin.Close();stdout.Close();return nil,err};defer func(){cancel();stdin.Close();stdout.Close();command.Wait()}();if _,err=io.WriteString(stdin,"{\"type\":\"get_available_models\"}\n{\"type\":\"get_commands\"}\n");err!=nil{return nil,err}
    scanner:=bufio.NewScanner(io.LimitReader(stdout,2097153));scanner.Buffer(make([]byte,4096),524289);result:=map[string]any{}
    for scanner.Scan(){var response struct{Type,Command string;Success bool;Data struct{Models []struct{Provider,ID,Name string};Commands []struct{Name,Description,Source string}}};if json.Unmarshal(scanner.Bytes(),&response)!=nil{return nil,ErrIsolation};if response.Type!="response"{continue};if !response.Success{return nil,ErrIsolation}
        switch response.Command{case "get_available_models":rows:=[]map[string]string{};if len(response.Data.Models)>2000{return nil,ErrIsolation};for _,model:=range response.Data.Models{if len(model.Provider)+len(model.ID)+len(model.Name)>1024{return nil,ErrIsolation};rows=append(rows,map[string]string{"provider":model.Provider,"id":model.ID,"name":model.Name})};result["models"]=rows
        case "get_commands":rows:=[]map[string]string{};if len(response.Data.Commands)>1024{return nil,ErrIsolation};for _,skill:=range response.Data.Commands{if skill.Source=="skill"{if len(skill.Name)+len(skill.Description)>8192{return nil,ErrIsolation};rows=append(rows,map[string]string{"name":skill.Name,"description":skill.Description})}};result["skills"]=rows}
        if len(result)==2{return result,nil}
    };return nil,ErrIsolation
}
func(p *IsolatedPolicy)runExtension(ctx context.Context,request BrokerRequest)(extensionReply,error){
    empty:=extensionReply{};profile,ok:=p.profiles[request.Principal]
    if !ok||!adapter.Lookup(profile.Native.Type).Skills||!validExtension(request.Extension)||request.Session!=""||request.Run!=nil||request.Task!=nil||request.Before!=nil||request.External!=nil||request.ProjectID!=""||request.Rows!=0||request.Cols!=0||!reflect.DeepEqual(request.Plan,adapter.Plan{}){return empty,ErrIsolation}
    if profile.validateHome()!=nil||platform.RootPath(profile.Native.Executable,false)!=nil||adapter.Lookup(profile.Native.Type).UsesBridge()&&platform.RootPath(profile.Native.PiEntry,false)!=nil{return empty,ErrIsolation};worker,err:=os.Executable();if err!=nil||platform.RootPath(worker,false)!=nil{return empty,ErrIsolation}
    if request.Extension.Method=="skill.install"||strings.HasPrefix(request.Extension.Method,"plugins.")&&request.Extension.Method!="plugins.search"{if _,_,err=p.SkillLocation(profile.Principal);err!=nil{return empty,err}}
    if request.Extension.Method=="composer.catalog"{
        if !adapter.Lookup(profile.Native.Type).UsesBridge(){return empty,ErrIsolation}
        entry,release,e:=p.acquireRuntime(profile.Native,"");if e!=nil{return empty,e};defer release()
        profile.Native.PiEntry=entry
    }
    ctx,cancel:=context.WithTimeout(ctx,95*time.Second);defer cancel();raw,_:=json.Marshal(extensionWorker{*request.Extension,profile.Native,profile.Home,profile.SSHLogin});command:=exec.CommandContext(ctx,worker,"--native-extension");command.Dir=profile.Home;command.Env=append([]string{},profile.Native.Environment...);command.Stdin=bytes.NewReader(raw);command.WaitDelay=time.Second
    command.SysProcAttr=&syscall.SysProcAttr{Credential:profile.credential()}
    captured:=&taskOutput{limit:524288,cancel:cancel};command.Stdout=taskWriter{captured,true};command.Stderr=taskWriter{captured,false};if command.Run()!=nil||captured.overflow{return empty,ErrIsolation};var reply extensionReply;if json.Unmarshal(captured.stdout.Bytes(),&reply)!=nil||(reply.Error!=""&&reply.Error!="NATIVE_EXTENSION_UNAVAILABLE"){return empty,ErrIsolation};return reply,nil
}
func serveExtension(conn *net.UnixConn,policy *IsolatedPolicy,request BrokerRequest)error{
    ctx,cancel:=context.WithTimeout(context.Background(),100*time.Second);defer cancel();conn.SetReadDeadline(time.Time{});done:=make(chan struct{});go func(){defer close(done);var extra [1]byte;conn.Read(extra[:]);cancel()}();defer func(){conn.Close();<-done}()
    reply,err:=policy.runExtension(ctx,request);if err!=nil{reply=extensionReply{Error:"NATIVE_EXTENSION_UNAVAILABLE"}};raw,_:=json.Marshal(reply);conn.SetWriteDeadline(time.Now().Add(5*time.Second));if binary.Write(conn,binary.BigEndian,uint32(len(raw)))!=nil{return ErrIsolation};_,err=conn.Write(raw);return err
}
func CallIsolatedExtension(ctx context.Context,socket,principal string,request ExtensionRequest)(json.RawMessage,error){
    if !validExtension(&request){return nil,ErrIsolation};conn,err:=connectBroker(ctx,socket);if err!=nil{return nil,err};defer conn.Close();conn.SetDeadline(time.Now().Add(105*time.Second));done:=make(chan struct{});defer close(done);go func(){select{case <-ctx.Done():conn.Close();case <-done:}}()
    if writeTaskFrame(conn,BrokerRequest{Delegation:nativeRoute(ctx),Version:1,Operation:"extension",Principal:principal,Extension:&request})!=nil{return nil,ErrIsolation};var size uint32;if binary.Read(conn,binary.BigEndian,&size)!=nil||size==0||size>524288{return nil,ErrIsolation};raw:=make([]byte,size);if _,err=io.ReadFull(conn,raw);err!=nil{return nil,ErrIsolation};var reply extensionReply;if json.Unmarshal(raw,&reply)!=nil||reply.Error!=""||len(reply.Result)==0{return nil,ErrIsolation};return reply.Result,nil
}
