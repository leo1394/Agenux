package agentruntime

import (
    "agenux-cli/internal/adapter"
    "context"
    "os"
    "path/filepath"
    "testing"
    "time"
)

func TestLiveCodexBinary(t *testing.T){
    version:=os.Getenv("AGENUX_TEST_CODEX_VERSION")
    active:=os.Getenv("AGENUX_TEST_CODEX")
    if version==""||active==""||os.Geteuid()==0{t.Skip("opt-in non-root package compatibility test")}
    ctx,cancel:=context.WithTimeout(context.Background(),4*time.Minute);defer cancel()
    def:=adapter.Lookup("codex")
    meta,err:=resolveBinary(ctx,def,version);if err!=nil{t.Fatal(err)}
    entry:=filepath.Join(t.TempDir(),"codex")
    if archive:=os.Getenv("AGENUX_TEST_CODEX_ARCHIVE");archive!=""{
        f,e:=os.Open(archive);if e!=nil{t.Fatal(e)};defer f.Close()
        err=unpackBinary(f,meta,entry)
    }else{err=downloadBinary(ctx,meta,entry)}
    if err!=nil{t.Fatal(err)}
    helper,e:=os.Lstat(filepath.Join(filepath.Dir(entry),"codex-code-mode-host"))
    if e!=nil||!helper.Mode().IsRegular()||helper.Mode().Perm()!=0755{t.Fatal("missing Codex code mode host",e)}
    sandbox:=sandbox{dir:t.TempDir()}
    actual,err:=probeBinary(ctx,sandbox,entry,def);if err!=nil||actual!=meta.Version{t.Fatal(actual,err)}
    if err=probeConversation(ctx,sandbox,def,active,entry);err!=nil{t.Fatal(err)}
}

func TestCodexRevisionSelection(t *testing.T){
    n:=adapter.Profile{Type:"codex",Executable:"/opt/codex",DataRoot:t.TempDir()}
    r:=RuntimeRevisions{RevisionRoot(n,997),n}
    var err error
    if err=os.Mkdir(r.Root,0700);err!=nil{t.Fatal(err)}
    if r.entry(deployedVersion)!=n.Executable||filepath.Base(r.entry("0.163.0"))!="codex"{t.Fatal("wrong executable")}
    if err=r.activate(deployedVersion,"0.163.0");err!=nil{t.Fatal(err)}
    selected,err:=r.selection();if err!=nil||selected.Active!="0.163.0"||selected.Previous!=deployedVersion{t.Fatal("activation",err)}
    if err=r.activate(selected.Active,selected.Previous);err!=nil{t.Fatal(err)}
    selected,err=r.selection();if err!=nil||r.entry(selected.Active)!=n.Executable||selected.Previous!="0.163.0"{t.Fatal("restore selection",err)}
    if err=os.WriteFile(filepath.Join(r.Root,"selection.json"),[]byte(`{"Active":"../../pi","Previous":"deployed"}`),0600);err!=nil{t.Fatal(err)}
    if _,err=r.selection();err==nil{t.Fatal("invalid runtime path")}
}

