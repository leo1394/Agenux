package deployment

import (
    "context"
    "os"
    "path/filepath"
    "strings"
    "testing"
)
func TestInstallFileJournalRecoversAfterReopen(t *testing.T){
    dir:=t.TempDir();os.Chmod(dir,0700);j,err:=openInstallJournal(dir,uint32(os.Geteuid()));if err!=nil{t.Fatal(err)}
    if other,err:=openInstallJournal(dir,uint32(os.Geteuid()));err==nil{other.Close();t.Fatal("concurrent installer")}
    digest:=strings.Repeat("a",64);host:=&testInstallHost{fail:"install-files"};tx:=InstallTransaction{j,host}
    if tx.Apply(context.Background(),"default",digest)==nil{t.Fatal("failure hidden")};j.Close()
    j,err=openInstallJournal(dir,uint32(os.Geteuid()));if err!=nil{t.Fatal(err)};defer j.Close();tx.Journal=j
    if err=tx.Recover(context.Background(),"default",digest);err!=nil{t.Fatal(err)}
    state,err:=j.Load();if err!=nil||state.Status!="rolled-back"{t.Fatal(state,err)}
    if info,err:=os.Stat(filepath.Join(dir,"install-transaction.json"));err!=nil||info.Mode().Perm()!=0600{t.Fatal("journal permissions",err)}
}
func TestInstallJournalRejectsSymlinkAndCorruption(t *testing.T){
    dir:=t.TempDir();os.Chmod(dir,0700);path:=filepath.Join(dir,"install-transaction.json")
    if os.Symlink(filepath.Join(dir,"other"),path)!=nil{t.Fatal("symlink")}
    if j,err:=openInstallJournal(dir,uint32(os.Geteuid()));err==nil{j.Close();t.Fatal("symlink")}
    os.Remove(path);os.WriteFile(path,[]byte(`{"version":1}`),0600)
    if j,err:=openInstallJournal(dir,uint32(os.Geteuid()));err==nil{j.Close();t.Fatal("corrupt journal")}
}
func TestCommittedFileJournalAllowsExplicitRollbackOnly(t *testing.T){
    dir:=t.TempDir();os.Chmod(dir,0700);j,err:=openInstallJournal(dir,uint32(os.Geteuid()));if err!=nil{t.Fatal(err)}
    digest:=strings.Repeat("b",64);tx:=InstallTransaction{j,&testInstallHost{}}
    if err=tx.Apply(context.Background(),"default",digest);err!=nil{t.Fatal(err)};j.Close()
    j,err=openInstallJournal(dir,uint32(os.Geteuid()));if err!=nil{t.Fatal(err)};defer j.Close();tx.Journal=j
    if err=tx.Recover(context.Background(),"default",digest);err!=ErrInstallPending{t.Fatal("implicit recovery undid committed install",err)}
    state,err:=j.Load();if err!=nil{t.Fatal(err)};invalid:=state;invalid.Status="applying";invalid.Completed=0
    if err=j.Store(invalid);err!=ErrInstallPending{t.Fatal("committed install allowed forward reset",err)}
    if err=tx.Rollback(context.Background(),"default",digest);err!=nil{t.Fatal(err)}
    state,err=j.Load();if err!=nil||state.Status!="rolled-back"{t.Fatal(state,err)}
    if err=tx.Rollback(context.Background(),"default",digest);err!=nil{t.Fatal("idempotent rollback",err)}
}
