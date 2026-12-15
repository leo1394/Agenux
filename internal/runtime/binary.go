package agentruntime

import (
    "agenux-cli/internal/platform"
    "agenux-cli/internal/execution/process"
    "archive/tar"
    "compress/gzip"
    "context"
    "crypto/sha512"
    "encoding/base64"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net/http"
    "os"
    "path/filepath"
    "runtime"
    "strings"

    "agenux-cli/internal/adapter"
)

func registryResponse(ctx context.Context,url string)(io.ReadCloser,error){
    req,err:=http.NewRequestWithContext(ctx,"GET",url,nil)
    if err!=nil{return nil,err}
    resp,err:=http.DefaultClient.Do(req)
    if err!=nil{return nil,err}
    if resp.StatusCode!=http.StatusOK{resp.Body.Close();return nil,fmt.Errorf("package registry returned %s",resp.Status)}
    return resp.Body,nil
}

func(r RuntimeRevisions) UpgradeOpenCode(ctx context.Context,version string,check bool)error{
    if adapter.Lookup(r.Native.Type).Protocol()!=adapter.SessionAPI{return ErrIsolation}
    return r.UpgradeBinary(ctx,version,check)
}

type binaryRelease struct{
    Name,Version string
    Dist struct{Integrity,Tarball string}
    Engines struct{Node string}
    Member,Companion string `json:"-"`
    Digest,Local string `json:"-"`
    Standalone bool `json:"-"`
}

func resolveBinary(ctx context.Context,def adapter.Definition,version string)(binaryRelease,error){
    var meta binaryRelease
    if version==""{version="latest"}
    if !def.ExecutableRuntime(){return meta,ErrIsolation}
    if version!="latest"&&!releaseVersion(def,version){return meta,errors.New("invalid runtime release")}
    if def.CLI.Cask!=""{return caskRelease(ctx,def,version,runtime.GOOS,runtime.GOARCH)}
    if def.BinaryPackage==nil&&def.CLI.Package==""{return localRelease(def,version)}
    arch:=runtime.GOARCH
    if arch=="amd64"{arch="x64"}
    pkg,suffix,member:=def.CLI.Package,"",def.CLI.Entry
    if def.BinaryPackage!=nil{pkg,suffix,member=def.BinaryPackage(runtime.GOOS,arch)}
    if pkg==""||member==""{return meta,errors.New("unsupported runtime platform")}
    registry:="https://registry.npmjs.org/"+pkg
    read:=func(v string)(binaryRelease,error){
        var m binaryRelease
        body,err:=registryResponse(ctx,registry+"/"+v)
        if err!=nil{return m,err};defer body.Close()
        if json.NewDecoder(io.LimitReader(body,4<<20)).Decode(&m)!=nil||m.Name!=pkg||v!="latest"&&m.Version!=v{return m,errors.New("invalid runtime package metadata")}
        return m,nil
    }
    if suffix!=""&&version=="latest"{
        base,err:=read(version);if err!=nil{return meta,err}
        if !semanticVersion.MatchString(base.Version){return meta,errors.New("invalid stable runtime version")}
        version=base.Version
    }
    meta,err:=read(version+suffix);if err!=nil{return meta,err}
    if meta.Dist.Tarball!=registry+"/-/"+filepath.Base(pkg)+"-"+meta.Version+".tgz"||!strings.HasPrefix(meta.Dist.Integrity,"sha512-"){return meta,errors.New("invalid runtime distribution")}
    meta.Version=strings.TrimSuffix(meta.Version,suffix)
    if !releaseVersion(def,meta.Version){return meta,errors.New("invalid runtime version")}
    meta.Member=member;meta.Companion=def.Companion
    return meta,nil
}

func probeBinary(ctx context.Context,sandbox sandbox,entry string,def adapter.Definition)(string,error){
    cmd:=sandbox.command(ctx,entry,"--version")
    cmd.Env=def.LaunchEnvironment(cmd.Env)
    raw,err:=cmd.Output()
    if err!=nil{return "",fmt.Errorf("runtime version probe: %w",err)}
    if def.TerminalOnly(){return terminalVersion(def,string(raw))}
    version,ok:=strings.CutPrefix(strings.TrimSpace(string(raw)),def.VersionPrefix)
    if !ok||!semanticVersion.MatchString(version){return "",errors.New("unexpected runtime version")}
    return version,nil
}

func probeConversation(ctx context.Context,sandbox sandbox,def adapter.Definition,active,entry string)error{
    if def.TerminalOnly(){
        cmd:=sandbox.command(ctx,entry,"--help")
        cmd.Env=def.LaunchEnvironment(cmd.Env)
        return cmd.Run()
    }
    return process.ProbeUpgrade(ctx,def,sandbox.dir,sandbox.cred,active,entry)
}

func(r RuntimeRevisions) UpgradeBinary(ctx context.Context,version string,check bool)error{
    return r.upgradeBinary(ctx,version,check,false)
}
func(r RuntimeRevisions) upgradeBinary(ctx context.Context,version string,check,auto bool)error{
    def:=adapter.Lookup(r.Native.Type)
    pin:=!auto&&!check&&version!=""&&version!="latest"
    meta,err:=resolveBinary(ctx,def,version);if err!=nil{return err}
    lock,err:=r.changeLock();if err!=nil{return err};defer lock.Close()
    selected,err:=r.selection();if err!=nil{return err}
    if auto{if on,e:=r.autoEnabled();e!=nil||!on{return e}}
    sandbox,err:=newSandbox();if err!=nil{return err};defer os.RemoveAll(sandbox.dir)
    active:=r.entry(selected.Active)
    if err=platform.RootPath(active,false);err!=nil{return err}
    baseline,err:=probeBinary(ctx,sandbox,active,def);if err!=nil{return err}
    order,err:=upgradeOrder(def,baseline,meta.Version);if err!=nil{return err}
    if auto&&order<=0{return nil}
    target:=filepath.Join(r.Root,meta.Version)
    entry:=r.entry(meta.Version)
    stage:=""
    if _,err=os.Lstat(target);os.IsNotExist(err){
        stage,err=os.MkdirTemp(r.Root,".stage-");if err!=nil{return err};defer os.RemoveAll(stage)
        if err=os.Chmod(stage,0755);err!=nil{return err}
        entry,err=stageProgram(ctx,def,meta,stage);if err!=nil{return err}
        digest,err:=treeDigest(stage);if err!=nil{return err}
        if err=AtomicRuntimeFile(filepath.Join(stage,"tree.sha256"),[]byte(digest));err!=nil{return err}
    }else if err!=nil{return err}else if err=verifyRuntimeTree(target);err!=nil{return err}
    candidate,err:=probeBinary(ctx,sandbox,entry,def)
    if err!=nil||candidate!=meta.Version{return errors.New("runtime candidate version probe failed")}
    if err=probeConversation(ctx,sandbox,def,active,entry);err!=nil{return fmt.Errorf("verify native session compatibility: %w",err)}
    if check{return nil}
    if err=ctx.Err();err!=nil{return err}
    if pin{if err=r.setAuto(false);err!=nil{return err}}
    if baseline==meta.Version{return nil}
    if stage!=""{if err=os.Rename(stage,target);err!=nil{return err}}
    return r.activate(selected.Active,meta.Version)
}

// Shared by the package verifier and deployment pin checks. Linux Codex
// binaries can exceed 256 MiB even when the compressed package is smaller.
const MaxRuntimeBinarySize = 512<<20

func downloadBinary(ctx context.Context,meta binaryRelease,dest string)error{
    body,err:=registryResponse(ctx,meta.Dist.Tarball);if err!=nil{return err};defer body.Close()
    return unpackBinary(body,meta,dest)
}
func unpackBinary(body io.Reader,meta binaryRelease,dest string)error{
    cache,err:=os.CreateTemp(filepath.Dir(dest),".download-");if err!=nil{return err}
    defer os.Remove(cache.Name());defer cache.Close()
    hash:=sha512.New()
    const limit=MaxRuntimeBinarySize
    size,err:=io.Copy(io.MultiWriter(cache,hash),io.LimitReader(body,limit+1))
    if err!=nil{return err}
    if size>limit||meta.Dist.Integrity!="sha512-"+base64.StdEncoding.EncodeToString(hash.Sum(nil)){return errors.New("runtime package integrity mismatch")}
    if _,err=cache.Seek(0,0);err!=nil{return err}
    gz,err:=gzip.NewReader(cache);if err!=nil{return err};defer gz.Close()
    archive:=tar.NewReader(io.LimitReader(gz,2*limit+1))
    wanted:=map[string]string{meta.Member:dest}
    if meta.Companion!=""{
        if filepath.Base(meta.Companion)!=meta.Companion||meta.Companion=="."||meta.Companion==".."{return ErrIsolation}
        wanted[filepath.Join(filepath.Dir(meta.Member),meta.Companion)]=filepath.Join(filepath.Dir(dest),meta.Companion)
    }
    for len(wanted)>0{
        h,err:=archive.Next();if err!=nil{return fmt.Errorf("locate runtime binary: %w",err)}
        target,ok:=wanted[h.Name];if !ok{continue}
        if h.Typeflag!=tar.TypeReg||h.Size<=0||h.Size>limit{return errors.New("invalid runtime binary")}
        f,err:=os.OpenFile(target,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0755);if err!=nil{return err}
        defer f.Close()
        if _,err=io.CopyN(f,archive,h.Size);err!=nil{return err}
        if err=f.Chmod(0755);err!=nil{return err}
        if err=f.Sync();err!=nil{return err}
        delete(wanted,h.Name)
    }
    return nil
}

// InstallBinary provisions a new immutable program for a production plan.
// Existing pins are never overwritten. Managed changes use UpgradeBinary.
func InstallBinary(ctx context.Context,kind,version,dest string)(string,error){
    def:=adapter.Lookup(kind)
    parent:=filepath.Dir(dest)
    if os.Geteuid()!=0||!def.ExecutableRuntime()||!filepath.IsAbs(dest)||filepath.Clean(dest)!=dest||platform.RootPath(parent,true)!=nil{return "",ErrIsolation}
    if _,err:=os.Lstat(dest);!os.IsNotExist(err){return "",errors.New("runtime destination must be new")}
    meta,err:=resolveBinary(ctx,def,version);if err!=nil{return "",err}
    stage,err:=os.MkdirTemp(parent,".runtime-");if err!=nil{return "",err};defer os.RemoveAll(stage)
    if err=os.Chmod(stage,0755);err!=nil{return "",err}
    entry,err:=stageProgram(ctx,def,meta,stage);if err!=nil{return "",err}
    sandbox,err:=newSandbox();if err!=nil{return "",err};defer os.RemoveAll(sandbox.dir)
    actual,err:=probeBinary(ctx,sandbox,entry,def)
    if err!=nil||actual!=meta.Version{return "",errors.New("runtime installation probe failed")}
    if err=probeConversation(ctx,sandbox,def,entry,entry);err!=nil{return "",err}
    if def.BinaryPackage==nil&&!meta.Standalone{
        if err=installBundle(stage,dest,kind);err!=nil{return "",err}
        return actual,nil
    }
    companion:=""
    if meta.Companion!=""{
        companion=filepath.Join(parent,meta.Companion)
        if err=os.Link(filepath.Join(filepath.Dir(entry),meta.Companion),companion);err!=nil{return "",err}
    }
    if err=os.Link(entry,dest);err!=nil{
        if companion!=""{os.Remove(companion)}
        return "",err
    }
    return actual,nil
}
