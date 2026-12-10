//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/adapter"
    "bytes"
    "context"
    "encoding/binary"
    "encoding/json"
    "io"
    "net"
    "os"
    "os/exec"
    "path/filepath"
    "reflect"
    "syscall"
    "time"
)
type HistoryImportRequest struct{SourceID string;Digest string;Import bool}
type importWorker struct{Source adapter.HistorySource;Profile adapter.Profile;Directory string;Data []byte}
type importReply struct{NativeID string `json:"nativeId,omitempty"`;Error string `json:"error,omitempty"`}
func readImportSource(source adapter.HistorySource)([]byte,error){
    if adapter.ValidateHistorySource(source)!=nil{return nil,adapter.ErrHistoryConfig};if source.State!="snapshot"{return nil,adapter.ErrHistoryBusy};path:=filepath.Join(source.Root,source.File);if rootPath(path,false)!=nil{return nil,adapter.ErrHistorySource}
    fd,e:=syscall.Open(path,syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0);if e!=nil{return nil,adapter.ErrHistorySource};file:=os.NewFile(uintptr(fd),"registered snapshot");defer file.Close();before,e:=file.Stat();if e!=nil||!before.Mode().IsRegular()||before.Size()>8388608||before.Sys().(*syscall.Stat_t).Nlink!=1{return nil,adapter.ErrHistorySource};data,e:=io.ReadAll(io.LimitReader(file,8388609));after,statErr:=file.Stat();if e!=nil||statErr!=nil||before.Size()!=after.Size()||!before.ModTime().Equal(after.ModTime())||int64(len(data))!=before.Size(){return nil,adapter.ErrHistoryBusy};if e=adapter.ValidateSnapshot(source,data);e!=nil{return nil,e};return data,nil
}
func privateImportFile(path string,limit int64)([]byte,error){
    fd,e:=syscall.Open(path,syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0);if e!=nil{return nil,e};f:=os.NewFile(uintptr(fd),"native import");defer f.Close();st,e:=f.Stat();if e!=nil||!st.Mode().IsRegular()||st.Mode().Perm()!=0600||st.Sys().(*syscall.Stat_t).Uid!=uint32(os.Geteuid())||st.Sys().(*syscall.Stat_t).Nlink!=1||st.Size()>limit{return nil,adapter.ErrImportConflict};data,e:=io.ReadAll(io.LimitReader(f,limit+1));if e!=nil||int64(len(data))>limit{return nil,adapter.ErrImportConflict};return data,nil
}
func writeImportExclusive(path string,data []byte)error{f,e:=os.OpenFile(path,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600);if e!=nil{return e};defer f.Close();if _,e=f.Write(data);e!=nil{return e};return f.Sync()}
func RunHistoryImportWorker(input io.Reader,output io.Writer)error{
    if os.Geteuid()==0{return ErrIsolation};var spec importWorker;decoder:=json.NewDecoder(io.LimitReader(input,12000000));decoder.DisallowUnknownFields();if decoder.Decode(&spec)!=nil||decoder.Decode(new(any))!=io.EOF||adapter.ValidateSnapshot(spec.Source,spec.Data)!=nil||spec.Profile.Type!=spec.Source.Type||spec.Directory!=adapter.HistoryDirectory(spec.Profile,spec.Source.Principal,adapter.HistorySessionID(spec.Source)){return ErrIsolation}
    if ownedHome(spec.Directory,uint32(os.Geteuid()))!=nil{return ErrIsolation};native,err:=importNativeSnapshot(spec);reply:=importReply{NativeID:native};if err!=nil{reply.NativeID="";reply.Error=adapter.ImportError(err).Error()};return json.NewEncoder(output).Encode(reply)
}
func importNativeSnapshot(spec importWorker)(string,error){
    directory:=spec.Directory;marker:=filepath.Join(directory,".agenux-import-source.json");expected,_:=json.Marshal(map[string]string{"sourceKey":adapter.HistorySourceKey(spec.Source),"sourceDigest":spec.Source.SHA256});saved,e:=privateImportFile(marker,4096)
    if os.IsNotExist(e){entries,e:=os.ReadDir(directory);if e!=nil||len(entries)!=0{return "",adapter.ErrImportConflict};if e=writeImportExclusive(marker,expected);e!=nil{return "",adapter.ErrImportConflict}}else if e!=nil||!bytes.Equal(saved,expected){return "",adapter.ErrImportConflict}
    payload,native,e:=adapter.CloneHistory(spec.Source.Type,spec.Data,adapter.HistorySourceKey(spec.Source),adapter.HistorySessionID(spec.Source),directory);if e!=nil{return "",e};name:="pi.jsonl";if spec.Source.Type=="opencode"{name="opencode-export.json"};path:=filepath.Join(directory,name)
    existing,e:=privateImportFile(path,10000000);if os.IsNotExist(e){if e=writeImportExclusive(path,payload);e!=nil{return "",adapter.ErrImportConflict}}else if e!=nil{return "",adapter.ErrImportConflict}else if spec.Source.Type=="pi"{if !bytes.Equal(existing,payload){return "",adapter.ErrImportConflict}}else{
        var a,b map[string]json.RawMessage;if json.Unmarshal(existing,&a)!=nil||json.Unmarshal(payload,&b)!=nil{return "",adapter.ErrImportConflict};var x,y any;if json.Unmarshal(a["messages"],&x)!=nil||json.Unmarshal(b["messages"],&y)!=nil||!reflect.DeepEqual(x,y){return "",adapter.ErrImportConflict};var info struct{ID,Directory string};if json.Unmarshal(a["info"],&info)!=nil||info.ID!=native||info.Directory!=directory{return "",adapter.ErrImportConflict};payload=existing
    }
    if spec.Source.Type=="pi"{return native,nil}
    run:=func(args ...string)([]byte,error){ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel();captured:=&taskOutput{limit:10000000,cancel:cancel};command:=exec.CommandContext(ctx,spec.Profile.Executable,args...);command.Dir=directory;command.Env=append([]string{},spec.Profile.Environment...);command.WaitDelay=time.Second;command.Stdout=taskWriter{captured,true};command.Stderr=taskWriter{captured,false};if command.Run()!=nil||captured.overflow{return nil,adapter.ErrImportFailed};return captured.stdout.Bytes(),nil}
    if _,e=run("import",path);e!=nil{return "",e};exported,e:=run("export",native);if e!=nil{return "",e};var actual,expectedExport struct{Info struct{ID,Directory string};Messages any};if json.Unmarshal(exported,&actual)!=nil||json.Unmarshal(payload,&expectedExport)!=nil||actual.Info!=expectedExport.Info||!reflect.DeepEqual(actual.Messages,expectedExport.Messages){return "",adapter.ErrImportFailed};return native,nil
}
func(p *IsolatedPolicy)historyImport(ctx context.Context,request BrokerRequest)(importReply,error){
    empty:=importReply{};profile,ok:=p.profiles[request.Principal];if !ok||request.HistoryImport==nil||request.Extension!=nil||request.External!=nil||request.Task!=nil||request.Run!=nil||request.Before!=nil||request.ProjectID!=""||request.Rows!=0||request.Cols!=0||!reflect.DeepEqual(request.Plan,adapter.Plan{}){return empty,ErrIsolation}
    var source adapter.HistorySource;found:=false;for _,s:=range profile.History{if s.ID==request.HistoryImport.SourceID&&s.Principal==request.Principal{source=s;found=true;break}};if !found{return empty,adapter.ErrHistorySource};if source.SHA256!=request.HistoryImport.Digest{return empty,adapter.ErrHistoryBusy};data,e:=readImportSource(source);if e!=nil{return empty,e};if !request.HistoryImport.Import{if request.Session!=""{return empty,ErrIsolation};return empty,nil};sid:=adapter.HistorySessionID(source);if sid!=request.Session||rootPath(profile.Native.Executable,false)!=nil||prepareExecutionDirectory(profile,request.Principal,sid)!=nil{return empty,ErrIsolation}
    if profile.Native.Type=="opencode"{entry,release,e:=p.acquireRuntime(profile.Native,"");if e!=nil{return empty,e};defer release();profile.Native.Executable=entry}
    worker,e:=os.Executable();if e!=nil||rootPath(worker,false)!=nil{return empty,ErrIsolation};directory:=adapter.HistoryDirectory(profile.Native,request.Principal,sid);raw,_:=json.Marshal(importWorker{source,profile.Native,directory,data});ctx,cancel:=context.WithTimeout(ctx,70*time.Second);defer cancel();captured:=&taskOutput{limit:4096,cancel:cancel}
    command:=exec.CommandContext(ctx,worker,"--history-import");command.Dir=directory;command.Env=append([]string{},profile.Native.Environment...);command.Stdin=bytes.NewReader(raw);command.WaitDelay=time.Second;command.SysProcAttr=&syscall.SysProcAttr{Credential:&syscall.Credential{Uid:profile.UID,Gid:profile.GID,Groups:[]uint32{},NoSetGroups:false}};command.Stdout=taskWriter{captured,true};command.Stderr=taskWriter{captured,false};if command.Run()!=nil||captured.overflow{return empty,adapter.ErrImportFailed};var reply importReply;if json.Unmarshal(captured.stdout.Bytes(),&reply)!=nil{return empty,adapter.ErrImportFailed};return reply,nil
}
func serveHistoryImport(conn *net.UnixConn,policy *IsolatedPolicy,request BrokerRequest)error{
    ctx,cancel:=context.WithTimeout(context.Background(),75*time.Second);defer cancel();conn.SetReadDeadline(time.Time{});done:=make(chan struct{});go func(){defer close(done);var extra [1]byte;conn.Read(extra[:]);cancel()}();defer func(){conn.Close();<-done}();reply,err:=policy.historyImport(ctx,request);if err!=nil{reply=importReply{Error:adapter.ImportError(err).Error()}};raw,_:=json.Marshal(reply);conn.SetWriteDeadline(time.Now().Add(5*time.Second));if binary.Write(conn,binary.BigEndian,uint32(len(raw)))!=nil{return ErrIsolation};_,err=conn.Write(raw);return err
}
func ImportIsolatedHistory(socket string)adapter.ImportOperation{return func(ctx context.Context,source adapter.HistorySource,publish bool)(string,error){
    conn,err:=connectBroker(ctx,socket);if err!=nil{return "",err};defer conn.Close();conn.SetDeadline(time.Now().Add(80*time.Second));done:=make(chan struct{});defer close(done);go func(){select{case <-ctx.Done():conn.Close();case <-done:}}();sid:="";if publish{sid=adapter.HistorySessionID(source)}
    if writeTaskFrame(conn,BrokerRequest{Version:1,Operation:"history-import",Principal:source.Principal,Session:sid,HistoryImport:&HistoryImportRequest{source.ID,source.SHA256,publish}})!=nil{return "",adapter.ErrImportFailed};var size uint32;if binary.Read(conn,binary.BigEndian,&size)!=nil||size==0||size>4096{return "",adapter.ErrImportFailed};raw:=make([]byte,size);if _,err=io.ReadFull(conn,raw);err!=nil{return "",adapter.ErrImportFailed};var reply importReply;if json.Unmarshal(raw,&reply)!=nil{return "",adapter.ErrImportFailed};if reply.Error!=""{return "",adapter.ImportError(importCode(reply.Error))};return reply.NativeID,nil
}}
type importCode string
func(e importCode)Error()string{return string(e)}
