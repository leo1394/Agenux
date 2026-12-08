package main

import (
    "bytes"
    "errors"
    "os"
    "path/filepath"
    "strings"
    "syscall"
    "testing"
    "time"
)

func mfaWorkerFixture(t *testing.T)*mfaStateWorker{
    t.Helper();home:=t.TempDir();os.Chmod(home,0700)
    worker,err:=openMFAState(home);if err!=nil{t.Fatal(err)};t.Cleanup(func(){worker.lock.Close()});return worker
}
func TestMFAEnrollmentVectorAndInvalidCodes(t *testing.T){
    // RFC synthetic key; never enrolled into a real instance.
    key:=[]byte("12345678901234567890")
    counter,err:=enrollmentCounter(key,"287082",time.Unix(59,0));if err!=nil||counter!=1{t.Fatal("synthetic vector failed")}
    for _,code:=range []string{"","invalid","287082\n","１２３４５６","0000000"}{if _,err=enrollmentCounter(key,code,time.Unix(59,0));err==nil{t.Fatal("invalid code accepted")}}
}
func TestMFACommitAndRollbackNeverLowerCounter(t *testing.T){
    w:=mfaWorkerFixture(t);old:=bytes.Repeat([]byte{1},20);next:=bytes.Repeat([]byte{2},20)
    if err:=w.write("mfa.key",old,0400);err!=nil{t.Fatal(err)};w.write("mfa.counter",[]byte("40"),0600)
    safe,err:=w.commit(next,45);if err!=nil||!safe{t.Fatal("commit failed")}
    key,err:=w.key();if err!=nil||!bytes.Equal(key,next){t.Fatal("key not committed")}
    // The briefly started new service may already have consumed a later code.
    if err=w.write("mfa.counter",[]byte("48"),0600);err!=nil{t.Fatal(err)}
    if err=w.rollback();err!=nil{t.Fatal(err)}
    key,err=w.key();if err!=nil||!bytes.Equal(key,old){t.Fatal("old key not restored")}
    counter,err:=w.counter();if err!=nil||counter!=48{t.Fatal("replay counter rolled back")}
    if safe,err=w.commit(next,49);err==nil||!safe{t.Fatal("same worker committed twice")}
}
func TestMFAFailureAfterCounterRenameRestoresWithoutReplay(t *testing.T){
    w:=mfaWorkerFixture(t);old:=bytes.Repeat([]byte{1},20)
    w.write("mfa.key",old,0400);w.write("mfa.counter",[]byte("40"),0600)
    first:=true
    w.replace=func(name string,data []byte,mode os.FileMode)error{
        err:=w.write(name,data,mode)
        if first{first=false;return errors.New("synthetic sync failure after rename")};return err
    }
    safe,err:=w.commit(bytes.Repeat([]byte{2},20),45);if err==nil||!safe{t.Fatal("failed write did not recover")}
    key,_:=w.key();counter,_:=w.counter();if !bytes.Equal(key,old)||counter!=45{t.Fatal("unsafe recovery")}
}
func TestMFAFailedRollbackRemainsUnsafe(t *testing.T){
    w:=mfaWorkerFixture(t);w.write("mfa.key",bytes.Repeat([]byte{1},20),0400)
    w.replace=func(string,[]byte,os.FileMode)error{return errors.New("synthetic disk failure")}
    safe,err:=w.commit(bytes.Repeat([]byte{2},20),10);if err==nil||safe{t.Fatal("uncertain state marked safe")}
}
func TestMFAAdministrativeAndCoreLocksExcludeWriters(t *testing.T){
    w:=mfaWorkerFixture(t)
    if other,err:=openMFAState(w.home);err==nil{other.lock.Close();t.Fatal("second administrator admitted")}
    file,err:=openMFAFile(filepath.Join(w.home,"go-core.lock"),syscall.O_RDWR|syscall.O_CREAT,0600,0);if err!=nil{t.Fatal(err)};defer file.Close()
    if err=syscall.Flock(int(file.Fd()),syscall.LOCK_EX|syscall.LOCK_NB);err!=nil{t.Fatal(err)}
    if _,err=w.commit(bytes.Repeat([]byte{2},20),10);err==nil{t.Fatal("active core admitted")}
    if key,_:=w.key();key!=nil{t.Fatal("key changed under active core")}
}
func TestMFAWorkerRejectsLinkedKeyAndCounter(t *testing.T){
    for _,name:=range []string{"mfa.key","mfa.counter"}{t.Run(name,func(t *testing.T){
        w:=mfaWorkerFixture(t);target:=filepath.Join(w.home,"synthetic");os.WriteFile(target,[]byte("synthetic"),0600);os.Symlink(target,filepath.Join(w.home,name))
        if _,err:=w.commit(bytes.Repeat([]byte{2},20),10);err==nil{t.Fatal("symlink accepted")}
    })}
}
func TestMFARestartFailureStopsBeforeRollback(t *testing.T){
    var events []string;starts:=0
    service:=mfaServiceControl{running:func()(bool,error){return true,nil},stop:func()error{events=append(events,"stop");return nil},start:func()error{events=append(events,"start");starts++;if starts==1{return errors.New("synthetic start failure")};return nil}}
    call:=func(request mfaStateRequest)(mfaStateReply,error){events=append(events,request.Operation);return mfaStateReply{OK:true,Safe:true},nil}
    if err:=commitMFAWithService(call,service,bytes.Repeat([]byte{2},20),10);err==nil{t.Fatal("failed start hidden")}
    if strings.Join(events,",")!="stop,commit,start,stop,rollback,start"{t.Fatal(events)}
}
func TestMFAUncertainStateOrFailedStopNeverRestarts(t *testing.T){
    for _,stopFails:=range []bool{false,true}{
        starts,calls:=0,0
        service:=mfaServiceControl{running:func()(bool,error){return true,nil},stop:func()error{if stopFails{return errors.New("synthetic stop failure")};return nil},start:func()error{starts++;return nil}}
        call:=func(mfaStateRequest)(mfaStateReply,error){calls++;return mfaStateReply{Safe:false},errMFAAdmin}
        if err:=commitMFAWithService(call,service,bytes.Repeat([]byte{2},20),10);err==nil||starts!=0||stopFails&&calls!=0{t.Fatal("unsafe transition")}
    }
}
func TestMFASetupRefusesRedirectedStreams(t *testing.T){
    file,err:=os.CreateTemp(t.TempDir(),"synthetic");if err!=nil{t.Fatal(err)};defer file.Close()
    if err=privateMFATerminal(file,file);err==nil{t.Fatal("non-terminal accepted")}
    if st,_:=file.Stat();st.Size()!=0{t.Fatal("setup secret written to redirected output")}
}
