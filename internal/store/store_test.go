package store

import (
    "bufio"
    "errors"
    "fmt"
    "os/exec"
    "time"
    "os"
    "path/filepath"
    "syscall"
    "testing"
)

func checkPrivateDescriptor(t *testing.T,file *os.File){
    t.Helper()
    flags,_,err:=syscall.Syscall(syscall.SYS_FCNTL,file.Fd(),syscall.F_GETFD,0)
    if err!=0||flags&syscall.FD_CLOEXEC==0{t.Fatal("state lock could survive exec",err)}
}

func TestSingleWriterAndReopen(t *testing.T){
    home:=t.TempDir();os.Chmod(home,0700)
    a,err:=OpenCandidate(home);if err!=nil{t.Fatal(err)}
    checkPrivateDescriptor(t,a.lock)
    if b,err:=OpenCandidate(home);!errors.Is(err,ErrLocked){if b!=nil{b.Close()};t.Fatalf("second writer: %v",err)}
    err=a.Update(func(tx *Tx)error{return tx.Write("counter",[]byte("17"))});if err!=nil{t.Fatal(err)}
    if err=a.Close();err!=nil{t.Fatal(err)}
    if err=a.Update(func(*Tx)error{return nil});err!=ErrClosed{t.Fatal(err)}
    b,err:=OpenCandidate(home);if err!=nil{t.Fatal(err)};defer b.Close()
    err=b.Update(func(tx *Tx)error{data,err:=tx.Read("counter",16,0600);if string(data)!="17"{t.Fatal("state lost")};return err});if err!=nil{t.Fatal(err)}
}
func TestRejectsLegacyAndUnsafePaths(t *testing.T){
    for _,name:=range []string{"service-lock.sqlite","scheduler.sqlite","workspace-migration.json","symlink-lock","hardlink-lock","public-lock","version"}{
        t.Run(name,func(t *testing.T){
            home:=t.TempDir();os.Chmod(home,0700)
            switch name{
            case "symlink-lock":os.Symlink("missing",filepath.Join(home,"go-core.lock"))
            case "hardlink-lock":os.WriteFile(filepath.Join(home,"alias"),nil,0600);os.Link(filepath.Join(home,"alias"),filepath.Join(home,"go-core.lock"))
            case "public-lock":
                path:=filepath.Join(home,"go-core.lock")
                if err:=os.WriteFile(path,nil,0644);err!=nil{t.Fatal(err)}
                if err:=os.Chmod(path,0644);err!=nil{t.Fatal(err)}
            case "version":os.WriteFile(filepath.Join(home,"go-core.version"),[]byte("999\n"),0600)
            default:os.WriteFile(filepath.Join(home,name),nil,0600)
            }
            s,err:=OpenCandidate(home);if err==nil{s.Close();t.Fatal("unsafe store accepted")}
        })
    }
}
func TestAtomicWriteRefusesSymlinkAndTraversal(t *testing.T){
    home:=t.TempDir();os.Chmod(home,0700);s,err:=OpenCandidate(home);if err!=nil{t.Fatal(err)};defer s.Close()
    outside:=filepath.Join(t.TempDir(),"protected");os.WriteFile(outside,[]byte("original"),0600)
    os.Symlink(outside,filepath.Join(home,"counter"))
    err=s.Update(func(tx *Tx)error{
        if err:=tx.Write("../outside",nil);err!=ErrUnsafe{t.Fatal(err)}
        if _,err:=tx.Read("counter",128,0600);err==nil{t.Fatal("followed symlink")}
        return tx.Write("counter",[]byte("changed"))
    });if err!=ErrUnsafe{t.Fatal(err)}
    data,_:=os.ReadFile(outside);if string(data)!="original"{t.Fatal("modified outside state")}
}

func TestProcessLockReleasedOnCrash(t *testing.T){
    if os.Getenv("AGENUX_STORE_TEST_CHILD")=="1"{
        s,err:=OpenCandidate(os.Getenv("AGENUX_STORE_TEST_HOME"));if err!=nil{t.Fatal(err)};defer s.Close()
        if err=s.Update(func(tx *Tx)error{return tx.Write("committed",[]byte("durable"))});err!=nil{t.Fatal(err)}
        fmt.Println("locked")
        time.Sleep(time.Minute);return
    }
    home:=t.TempDir();os.Chmod(home,0700)
    cmd:=exec.Command(os.Args[0],"-test.run=^TestProcessLockReleasedOnCrash$")
    cmd.Env=append(os.Environ(),"AGENUX_STORE_TEST_CHILD=1","AGENUX_STORE_TEST_HOME="+home)
    out,err:=cmd.StdoutPipe();if err!=nil{t.Fatal(err)}
    if err=cmd.Start();err!=nil{t.Fatal(err)}
    t.Cleanup(func(){if cmd.ProcessState==nil{cmd.Process.Kill();cmd.Wait()}})
    ready:=make(chan string,1)
    go func(){line,_:=bufio.NewReader(out).ReadString('\n');ready<-line}()
    select{case line:=<-ready:if line!="locked\n"{t.Fatalf("child failed: %q",line)};case <-time.After(10*time.Second):t.Fatal("child timed out")}
    if s,err:=OpenCandidate(home);err!=ErrLocked{if s!=nil{s.Close()};t.Fatal("cross-process lock failed",err)}
    if err=cmd.Process.Kill();err!=nil{t.Fatal(err)}
    if err=cmd.Wait();err==nil{t.Fatal("expected killed child")}
    s,err:=OpenCandidate(home);if err!=nil{t.Fatal(err)};defer s.Close()
    if err=s.Update(func(tx *Tx)error{data,err:=tx.Read("committed",32,0600);if string(data)!="durable"{t.Fatal("committed state lost")};return err});err!=nil{t.Fatal(err)}
}

func TestTransactionCannotEscapeLockLifetime(t *testing.T){
    home:=t.TempDir();os.Chmod(home,0700);s,err:=OpenCandidate(home);if err!=nil{t.Fatal(err)}
    var captured *Tx
    if err=s.Update(func(tx *Tx)error{captured=tx;return nil});err!=nil{t.Fatal(err)}
    s.Close()
    if err=captured.Write("escaped",[]byte("no"));err!=ErrClosed{t.Fatal("escaped transaction wrote after unlock",err)}
    if _,err=captured.Read("go-core.version",16,0600);err!=ErrClosed{t.Fatal("escaped transaction read after unlock",err)}
}

func TestPrivateJSONFence(t *testing.T){
    dir:=t.TempDir()
    if err:=os.Chmod(dir,0700);err!=nil{t.Fatal(err)}
    lock,err:=LockPrivateDir(dir);if err!=nil{t.Fatal(err)};defer lock.Close()
    checkPrivateDescriptor(t,lock)
    if another,e:=LockPrivateDir(dir);e==nil{another.Close();t.Fatal("two writers")}
    path:=filepath.Join(dir,"state.json")
    if err=SaveJSON(path,"session");err!=nil{t.Fatal(err)}
    var v string
    if err=ReadJSON(path,128,&v);err!=nil||v!="session"{t.Fatal("roundtrip",err)}
    if ReadJSON(path,2,&v)==nil{t.Fatal("oversized")}
    link:=filepath.Join(dir,"alias")
    if err=os.Symlink(path,link);err!=nil{t.Fatal(err)}
    if ReadJSON(link,128,&v)==nil||SaveJSON(link,"changed")==nil{t.Fatal("followed symlink")}
    if err=os.Link(path,filepath.Join(dir,"second"));err!=nil{t.Fatal(err)}
    if ReadJSON(path,128,&v)==nil||SaveJSON(path,"changed")==nil{t.Fatal("shared inode")}
}
