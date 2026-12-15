package agentruntime

import (
    "agenux-cli/internal/adapter"
    "archive/tar"
    "bytes"
    "compress/gzip"
    "context"
    "crypto/sha256"
    "fmt"
    "os"
    "os/exec"
    "path/filepath"
    "strings"
    "testing"
    "time"
)

var terminals=[]string{"claude-code","deepseek-harness","antigravity","grok-build","kimi-code","codebuddy","zcode"}

func TestEngineRequirementDiagnostic(t *testing.T){
    var m binaryRelease
    m.Engines.Node="^24.22.3 || >=26.13.1"
    var d npmDiagnostic
    fmt.Fprint(&d,"npm error code EBAD","ENGINE\nprivate registry data",strings.Repeat("x",5000))
    msg:=d.failure(m).Error()
    if len(d.prefix)!=4096||!strings.Contains(msg,m.Engines.Node)||strings.Contains(msg,"private"){t.Fatal("unsafe npm diagnostic")}
    m.Engines.Node=">=26\nprivate"
    if strings.Contains(d.failure(m).Error(),"private"){t.Fatal("untrusted engine text")}
}

func TestUnifiedVersionBanner(t *testing.T){
    banner:="grok 2.0.21 (87734434fd21, public 1.0.112) [unified]\n"
    d:=adapter.Lookup("grok-build")
    if v,err:=terminalVersion(d,banner);err!=nil||v!="2.0.21"{t.Fatal(v,err)}
    if _,err:=terminalVersion(d,banner+"2.0.20");err==nil{t.Fatal("ambiguous version")}
    if _,err:=terminalVersion(adapter.Lookup("claude-code"),banner);err==nil{t.Fatal("foreign banner")}
}

func TestUpgradeChannel(t *testing.T){
    for _,tc:=range []struct{kind,a,b string;want int}{
        {"codex","0.99.0","0.100.0",1},{"pi","1.10.0","1.9.9",-1},{"pi","1.2.3","1.2.3",0},
        {"deepseek-harness","0.3.0-rc.2","0.3.0-rc.10",1},{"deepseek-harness","0.3.0","0.3.0-rc.2",-1},
        {"grok-build","2.0.9","2.0.21",1},
    }{
        d:=adapter.Lookup(tc.kind)
        if order,err:=upgradeOrder(d,tc.a,tc.b);err!=nil||order!=tc.want{t.Fatal(tc,order,err)}
        if v,e:=terminalVersion(d,"CLI v"+tc.a+" (agent)");e!=nil||v!=tc.a{t.Fatal(tc,e)}
    }
    for _,v:=range []string{"2.0.0","1.0.1-beta","1.0.2/../../etc","latest","1.1.0-rc.1","2026.12.14-b001b4d"}{
        if _,e:=upgradeOrder(adapter.Lookup("pi"),"1.0.0",v);e==nil{t.Fatal("unexpected version",v)}
    }
    r:=RuntimeRevisions{Root:t.TempDir(),Native:adapter.Profile{Type:"deepseek-harness"}}
    if on,e:=r.autoEnabled();e!=nil||!on{t.Fatal("default disabled",e)}
    if e:=r.setAuto(false);e!=nil{t.Fatal(e)}
    if on,e:=r.autoEnabled();e!=nil||on{t.Fatal("pause did not persist",e)}
    if err:=r.activate(deployedVersion,"0.3.0-rc.2");err!=nil{t.Fatal(err)}
    if s,e:=r.selection();e!=nil||s.Active!="0.3.0-rc.2"{t.Fatal(s,e)}
    r.Native.Type="codex"
    if _,e:=r.selection();e==nil{t.Fatal("foreign release selected")}
    if err:=r.setAuto(true);err!=nil{t.Fatal(err)}
    if on,e:=r.autoEnabled();e!=nil||!on{t.Fatal("could not enable",e)}
}

func TestGrokBuildRelease(t *testing.T){
    d:=adapter.Lookup("grok-build")
    data:=[]byte("standalone CLI")
    digest:=fmt.Sprintf("%x",sha256.Sum256(data))
    artifact:=func(platform string)caskArtifact{return caskArtifact{"https://x.ai/cli/unified/agent-host-2.0.21-"+platform,digest}}
    mac:=artifact("macos-aarch64")
    info:=caskMetadata{Token:"grok-build",Version:"2.0.21",URL:mac.URL,SHA256:mac.SHA256,Variations:map[string]caskArtifact{
        "tahoe":artifact("macos-x86_64"),"x86_64_linux":artifact("linux-x86_64"),"arm64_linux":artifact("linux-aarch64"),
    }}
    for _,system:=range []string{"darwin","linux"}{
        for _,cpu:=range []string{"amd64","arm64"}{
            m,err:=caskTarget(d,"latest",system,cpu,info)
            if err!=nil||!m.Standalone||m.Digest!=digest{t.Fatal(system,cpu,err)}
        }
    }
    if _,err:=caskTarget(d,"2.0.20","linux","amd64",info);err==nil{t.Fatal("mismatched version")}
    info.URL="https://example.invalid/grok"
    if _,err:=caskTarget(d,"latest","darwin","arm64",info);err==nil{t.Fatal("foreign binary")}
    path:=filepath.Join(t.TempDir(),"grok")
    if writeStandalone(bytes.NewReader(data),"wrong",path)==nil{t.Fatal("invalid digest accepted")}
    if _,err:=os.Stat(path);!os.IsNotExist(err){t.Fatal("unverified executable left behind")}
    if err:=writeStandalone(bytes.NewReader(data),digest,path);err!=nil{t.Fatal(err)}
    if st,err:=os.Stat(path);err!=nil||st.Mode().Perm()!=0755{t.Fatal("wrong permissions",err)}
}

func TestCaskPlatforms(t *testing.T){
    d:=adapter.Lookup("antigravity")
    a:=caskArtifact{"https://storage.googleapis.com/antigravity-public/antigravity-cli/1.5.30-6546581994995712/linux-x64/cli_linux_x64.tar.gz",strings.Repeat("1",64)}
    info:=caskMetadata{Token:d.CLI.Cask,Version:"1.5.30,6546581994995712",Variations:map[string]caskArtifact{"x86_64_linux":a}}
    if m,e:=caskTarget(d,"latest","linux","amd64",info);e!=nil||m.Version!="1.5.30"{t.Fatal(e)}
    if _,e:=caskTarget(d,"latest","linux","arm64",info);e==nil{t.Fatal("wrong platform")}
    a.URL="https://example.invalid/agent";info.Variations["x86_64_linux"]=a
    if _,e:=caskTarget(d,"latest","linux","amd64",info);e==nil{t.Fatal("untrusted source")}
}

func TestBundleDigestAndTraversal(t *testing.T){
    for _,name:=range []string{"zcode","../escape","/absolute"}{
        var raw bytes.Buffer
        gz:=gzip.NewWriter(&raw);tw:=tar.NewWriter(gz)
        if err:=tw.WriteHeader(&tar.Header{Name:name,Mode:0755,Size:2});err!=nil{t.Fatal(err)}
        tw.Write([]byte("ok"));tw.Close();gz.Close()
        stage:=t.TempDir();os.Mkdir(filepath.Join(stage,"node_modules"),0755)
        path:=filepath.Join(stage,"release");os.WriteFile(path,raw.Bytes(),0600)
        m:=binaryRelease{Local:path,Digest:strings.Repeat("0",64)}
        if stageArchive(context.Background(),m,stage)==nil{t.Fatal("unchecked archive")}
        m.Digest=fmt.Sprintf("%x",sha256.Sum256(raw.Bytes()))
        if err:=stageArchive(context.Background(),m,stage);(err==nil)!=(name=="zcode"){t.Fatal(name,err)}
    }
}

func TestBundleLauncherKeepsResources(t *testing.T){
    parent:=t.TempDir();dest:=filepath.Join(parent,"example cli")
    stage:=filepath.Join(parent,"stage");dir:=filepath.Join(stage,"node_modules")
    if err:=os.MkdirAll(dir,0755);err!=nil{t.Fatal(err)}
    if err:=os.WriteFile(filepath.Join(dir,"resource"),[]byte("ok"),0644);err!=nil{t.Fatal(err)}
    program:=`#!/bin/sh
[ -f "${0%/*}/resource" ] || exit 1
printf '%s' "$1"
`
    if err:=os.WriteFile(filepath.Join(dir,"zcode"),[]byte(program),0755);err!=nil{t.Fatal(err)}
    if err:=installBundle(stage,dest,"zcode");err!=nil{t.Fatal(err)}
    cmd:=exec.Command(dest,"literal;argument $HOME");cmd.Env=[]string{"PATH=/usr/bin:/bin"}
    data,err:=cmd.Output();if err!=nil||string(data)!="literal;argument $HOME"{t.Fatal("launcher changed arguments",err)}
}

func TestLiveReleaseMetadata(t *testing.T){
    if os.Getenv("AGENUX_TEST_RELEASE_METADATA")!="1"{t.Skip("public metadata check")}
    for _,kind:=range terminals{
        if kind=="zcode"{continue}
        t.Run(kind,func(t *testing.T){
            t.Parallel()
            ctx,cancel:=context.WithTimeout(context.Background(),50*time.Second);defer cancel()
            d:=adapter.Lookup(kind)
            m,err:=resolveBinary(ctx,d,"latest");if err!=nil{t.Fatal(err)}
            t.Log(kind,m.Version)
            if d.CLI.Cask!=""{
                for _,cpu:=range []string{"amd64","arm64"}{
                    if _,err=caskRelease(ctx,d,"latest","linux",cpu);err!=nil{t.Fatal(cpu,err)}
                }
            }
        })
    }
}

// Run only explicitly supplied binaries in fresh, credential-free homes.
func TestInstalledTerminalCLIs(t *testing.T){
    if os.Geteuid()==0{t.Skip("requires unprivileged CLI probes")}
    for _,kind:=range adapter.SystemTypes(){
        d:=adapter.Lookup(kind)
        if !d.TerminalOnly(){continue}
        key:="AGENUX_TEST_"+strings.ToUpper(strings.ReplaceAll(kind,"-","_"))
        entry:=os.Getenv(key)
        t.Run(kind,func(t *testing.T){
            if entry==""{t.Skip("set "+key+" to an installed CLI binary")}
            if !filepath.IsAbs(entry){t.Fatal("expected absolute path")}
            ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
            env:=sandbox{dir:t.TempDir()}
            version,err:=probeBinary(ctx,env,entry,d);if err!=nil{t.Fatal(err)}
            if err=probeConversation(ctx,env,d,entry,entry);err!=nil{t.Fatal(err)}
            t.Log(kind,version)
        })
    }
}
