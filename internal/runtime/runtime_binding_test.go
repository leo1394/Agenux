package agentruntime

import (
    "agenux-cli/internal/adapter"
    "bytes"
    "encoding/json"
    "os"
    "os/exec"
    "path/filepath"
    "strings"
    "testing"
)

const testBindingID="1440ccba-26d1-4be1-891f-ef9849f54519"

func codexBinding(t *testing.T)(adapter.Profile,RuntimeBinding){
    t.Helper()
    n:=adapter.Profile{Type:"codex",DataRoot:t.TempDir(),Executable:"/opt/agents/codex",Environment:[]string{"SECRET=do-not-publish"}}
    b,err:=BindingFor("codex-main",testBindingID,997,[]adapter.Profile{n})
    if err!=nil{t.Fatal(err)}
    return n,b
}

func TestNamedRuntimeUsesNativeProgram(t *testing.T){
    n,b:=codexBinding(t)
    native:=RuntimeRevisions{RevisionRoot(n,997),n}
    err:=os.Mkdir(native.Root,0755);if err!=nil{t.Fatal(err)}
    text:=b.Revisions()
    if len(text.Native.Environment)!=0||text.Native.DataRoot!=""||text.Root!=native.Root{t.Fatal("unexpected consumer profile")}
    check:=func(version string){
        t.Helper()
        a,e:=native.selection();if e!=nil{t.Fatal(e)}
        c,e:=text.selection();if e!=nil{t.Fatal(e)}
        if c.Active!=version||native.entry(a.Active)!=text.entry(c.Active){t.Fatal("split runtime",a,c)}
        if version==deployedVersion&&text.entry(c.Active)!=n.Executable{t.Fatal("independent fallback")}
    }
    check(deployedVersion)
    if err=native.activate(deployedVersion,"0.164.0");err!=nil{t.Fatal(err)}
    check("0.164.0")
    if err=native.activate("0.164.0",deployedVersion);err!=nil{t.Fatal(err)}
    check(deployedVersion)
}

func TestRuntimeBindingLifetime(t *testing.T){
    // POSIX record locks are process scoped. Inspect a real publication
    // from another process, just as the HTTPS service would.
    if path:=os.Getenv("AGENUX_TEST_BINDING_PATH");path!=""{
        b,err:=readBinding(path)
        if err!=nil||b.ID!=testBindingID||b.Name!="codex-main"{t.Fatal("live publication",err)}
        return
    }
    _,b:=codexBinding(t)
    dir:=t.TempDir()
    path:=filepath.Join(dir,b.Name+".json")
    closeBinding,err:=publishBinding(dir,b);if err!=nil{t.Fatal(err)}
    if stop,e:=publishBinding(dir,b);e==nil{stop();t.Fatal("duplicate publisher")}
    helper:=exec.Command(os.Args[0],"-test.run=^TestRuntimeBindingLifetime$")
    helper.Env=append(os.Environ(),"AGENUX_TEST_BINDING_PATH="+path)
    if out,err:=helper.CombinedOutput();err!=nil{t.Fatal(err,string(out))}
    if err=closeBinding();err!=nil{t.Fatal(err)}
    if _,err=readBinding(path);err==nil{t.Fatal("withdrawn binding accepted")}
    raw,_:=json.Marshal(b)
    if bytes.Contains(raw,[]byte("do-not-publish"))||strings.Contains(string(raw),"Environment"){t.Fatal("leaked native profile")}
    if err=os.WriteFile(path,raw,0644);err!=nil{t.Fatal(err)}
    if _,err=readBinding(path);err==nil{t.Fatal("abandoned publication accepted")}
}
