package execution

import (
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
    if r.native.Type!="opencode"{return ErrIsolation}
    if version==""{version="latest"}
    if version!="latest" && !piVersion.MatchString(version){return errors.New("expected stable OpenCode version X.Y.Z")}
    arch:=runtime.GOARCH
    if arch=="amd64"{arch="x64"}
    pkg:="opencode-"+runtime.GOOS+"-"+arch
    registry:="https://registry.npmjs.org/"+pkg
    body,err:=registryResponse(ctx,registry+"/"+version)
    if err!=nil{return err}
    var meta struct{Name,Version string;Dist struct{Integrity,Tarball string}}
    err=json.NewDecoder(io.LimitReader(body,4<<20)).Decode(&meta);body.Close()
    if err!=nil||meta.Name!=pkg||!piVersion.MatchString(meta.Version)||version!="latest"&&meta.Version!=version||meta.Dist.Tarball!=registry+"/-/"+pkg+"-"+meta.Version+".tgz"{return errors.New("invalid OpenCode release metadata")}
    lock,err:=r.changeLock();if err!=nil{return err};defer lock.Close()
    selected,err:=r.selection();if err!=nil{return err}
    target:=filepath.Join(r.root,meta.Version)
    entry:=r.entry(meta.Version)
    stage:=""
    if _,err=os.Lstat(target);os.IsNotExist(err){
        stage,err=os.MkdirTemp(r.root,".stage-");if err!=nil{return err};defer os.RemoveAll(stage)
        if err=os.Chmod(stage,0755);err!=nil{return err}
        dir:=filepath.Join(stage,"node_modules")
        if err=os.Mkdir(dir,0755);err!=nil{return err}
        if err=os.Chmod(dir,0755);err!=nil{return err}
        entry=filepath.Join(dir,"opencode")
        if err=downloadOpenCode(ctx,meta.Dist.Tarball,meta.Dist.Integrity,entry);err!=nil{return err}
        digest,err:=piTreeDigest(stage);if err!=nil{return err}
        if err=atomicRuntimeFile(filepath.Join(stage,"tree.sha256"),[]byte(digest));err!=nil{return err}
    }else if err!=nil{return err}else if err=verifyPiTree(target);err!=nil{return err}
    sandbox,err:=newPiSandbox();if err!=nil{return err};defer os.RemoveAll(sandbox.dir)
    current,err:=sandbox.command(ctx,r.entry(selected.Active),"--version").Output()
    if err!=nil{return fmt.Errorf("read active OpenCode version: %w",err)}
    baseline:=strings.TrimSpace(string(current))
    if !piVersion.MatchString(baseline)||strings.Split(baseline,".")[0]!=strings.Split(meta.Version,".")[0]{return errors.New("OpenCode major version change requires offline migration")}
    output,err:=sandbox.command(ctx,entry,"--version").Output()
    if err!=nil||strings.TrimSpace(string(output))!=meta.Version{return errors.New("OpenCode version probe failed")}
    plan:=adapter.Plan{Executable:r.entry(selected.Active),Directory:sandbox.dir,Environment:[]string{"HOME="+sandbox.dir,"PATH=/usr/bin:/bin","OPENCODE_DISABLE_AUTOUPDATE=true"}}
    session,err:=createOpenCode(ctx,plan,sandbox.cred)
    if err!=nil{return fmt.Errorf("create baseline OpenCode session: %w",err)}
    plan.Executable=entry
    err=withOpenCode(ctx,plan,sandbox.cred,func(ctx context.Context,address,password string)error{
        _,err:=newOpenCodeAPI(address,password,plan.Directory).history(ctx,session,nil)
        return err
    })
    if err!=nil{return fmt.Errorf("open baseline session with candidate OpenCode: %w",err)}
    if check||baseline==meta.Version{return nil}
    if stage!=""{if err=os.Rename(stage,target);err!=nil{return err}}
    return r.activate(selected.Active,meta.Version)
}

func downloadOpenCode(ctx context.Context,url,integrity,dest string)error{
    body,err:=registryResponse(ctx,url);if err!=nil{return err};defer body.Close()
    cache,err:=os.CreateTemp(filepath.Dir(dest),".download-");if err!=nil{return err}
    defer os.Remove(cache.Name());defer cache.Close()
    hash:=sha512.New()
    const limit=512<<20
    size,err:=io.Copy(io.MultiWriter(cache,hash),io.LimitReader(body,limit+1))
    if err!=nil{return err}
    if size>limit||integrity!="sha512-"+base64.StdEncoding.EncodeToString(hash.Sum(nil)){return errors.New("OpenCode package integrity mismatch")}
    if _,err=cache.Seek(0,0);err!=nil{return err}
    gz,err:=gzip.NewReader(cache);if err!=nil{return err};defer gz.Close()
    archive:=tar.NewReader(io.LimitReader(gz,limit+1))
    for{
        h,err:=archive.Next();if err!=nil{return fmt.Errorf("locate OpenCode binary: %w",err)}
        if h.Name!="package/bin/opencode"{continue}
        if h.Typeflag!=tar.TypeReg||h.Size<=0||h.Size>limit{return errors.New("invalid OpenCode binary")}
        f,err:=os.OpenFile(dest,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0755);if err!=nil{return err}
        defer f.Close()
        if _,err=io.CopyN(f,archive,h.Size);err!=nil{return err}
        if err=f.Chmod(0755);err!=nil{return err}
        return f.Sync()
    }
}
