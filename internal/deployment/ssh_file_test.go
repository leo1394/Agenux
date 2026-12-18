package deployment

import (
    "bytes"
    "context"
    "errors"
    "os"
    "path/filepath"
    "testing"
)
func TestSSHFileJournalSurvivesRestartAndPreservesMode(t *testing.T){
    dir:=t.TempDir();os.Chmod(dir,0700);path:=filepath.Join(dir,"sshd_config");os.WriteFile(path,[]byte("old\n"),0640)
    if err:=os.Chmod(path,0640);err!=nil{t.Fatal(err)}
    file,err:=openSSHFile(path,uint32(os.Getuid()));if err!=nil{t.Fatal(err)}
    if other,e:=openSSHFile(path,uint32(os.Getuid()));e==nil{other.Close();t.Fatal("concurrent installer admitted")}
    if err=file.Prepare([]byte("new\n"));err!=nil{t.Fatal(err)}
    if err=file.CompareReplace([]byte("old\n"),[]byte("new\n"));err!=nil{t.Fatal(err)};file.Close()
    recovered,err:=openSSHFile(path,uint32(os.Getuid()));if err!=nil{t.Fatal(err)};defer recovered.Close()
    if err=recovered.Prepare([]byte("other"));err==nil{t.Fatal("pending recovery overwritten")}
    old,next,err:=recovered.Journal();if err!=nil||!bytes.Equal(old,[]byte("old\n")){t.Fatal("missing durable snapshot")}
    if err=recovered.CompareReplace(next,old);err!=nil{t.Fatal(err)}
    if err=recovered.Finish(old);err!=nil{t.Fatal(err)}
    info,_:=os.Stat(path);if info.Mode().Perm()!=0640{t.Fatal("file mode changed")}
}
func TestSSHFileRefusesLinksAndConcurrentEdits(t *testing.T){
    dir:=t.TempDir();os.Chmod(dir,0700);path:=filepath.Join(dir,"sshd_config");os.WriteFile(path,[]byte("old"),0600)
    file,err:=openSSHFile(path,uint32(os.Getuid()));if err!=nil{t.Fatal(err)};defer file.Close()
    os.WriteFile(path,[]byte("administrator edit"),0600)
    if err=file.CompareReplace([]byte("old"),[]byte("new"));err==nil{t.Fatal("overwrote concurrent edit")}
    os.Rename(path,path+".real");os.Symlink(path+".real",path)
    if _,err=file.Read();err==nil{t.Fatal("followed symlink")}
}

func TestDurableSSHReloadRollbackAndCrashRecovery(t *testing.T){
    dir:=t.TempDir();os.Chmod(dir,0700);path:=filepath.Join(dir,"sshd_config");os.WriteFile(path,[]byte("old"),0600)
    file,err:=openSSHFile(path,uint32(os.Getuid()));if err!=nil{t.Fatal(err)};defer file.Close()
    calls:=0;validate:=func(context.Context,[]byte)error{return nil}
    reload:=func(context.Context)error{calls++;if calls==1{return errors.New("synthetic reload failure")};return nil}
    if err=file.ApplyDurable(context.Background(),func([]byte)([]byte,error){return []byte("new"),nil},validate,reload);err==nil{t.Fatal("reload failure hidden")}
    data,_:=file.Read();if string(data)!="old"||calls!=2{t.Fatal("rollback not confirmed")}
    if _,err=os.Stat(path+".agenux-journal");!os.IsNotExist(err){t.Fatal("completed journal retained")}
    if err=file.Prepare([]byte("new"));err!=nil{t.Fatal(err)}
    if err=file.CompareReplace([]byte("old"),[]byte("new"));err!=nil{t.Fatal(err)}
    file.Close();file,err=openSSHFile(path,uint32(os.Getuid()));if err!=nil{t.Fatal(err)};defer file.Close()
    if err=file.Recover(context.Background(),validate,func(context.Context)error{return nil});err!=nil{t.Fatal(err)}
    data,_=file.Read();if string(data)!="old"{t.Fatal("crash recovery failed")}
}

func TestCandidateSSHUsesPinnedEndpointAndCannotReplaceProduction(t *testing.T){
    for _,name:=range []string{"default","opencode-main","discover"}{if _,err:=CandidateSSHConfig([]byte("# untouched\n"),name,"/root/agenux","/root/s",true);err==nil{t.Fatal("production instance accepted")}}
    original:=[]byte("# existing configuration\nSubsystem sftp internal-sftp\n")
    next,err:=CandidateSSHConfig(original,"go-accept-core","/opt/agenux","/var/run/test.sock",true);if err!=nil{t.Fatal(err)}
    if !bytes.Contains(next,[]byte("/opt/agenux candidate-stdio --socket /var/run/test.sock")){t.Fatal("unpinned candidate proxy")}
    restored,err:=CandidateSSHConfig(next,"go-accept-core","","",false);if err!=nil||!bytes.Equal(original,restored){t.Fatal("candidate removal changed unrelated bytes",err)}
}
