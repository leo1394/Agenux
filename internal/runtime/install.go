package agentruntime

import (
    "agenux-cli/internal/platform"
    "agenux-cli/internal/adapter"
    "compress/gzip"
    "context"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "errors"
    "io"
    "os"
    "path/filepath"
    "regexp"
    "strings"
)

// Programs and all adjacent resources are staged under the same directory
// that RuntimeRevisions hashes, leases and atomically promotes.
func stageProgram(ctx context.Context,d adapter.Definition,m binaryRelease,stage string)(string,error){
    dir:=filepath.Join(stage,"node_modules")
    entry:=filepath.Join(dir,d.Type)
    if d.CLI.Package!=""{
        node,err:=stageNPM(ctx,d,m,stage);if err!=nil{return "",err}
        target:=filepath.Join(dir,d.CLI.Package,d.CLI.Entry)
        if platform.RootPath(target,false)!=nil{return "",ErrIsolation}
        return entry,writeLauncher(entry,node+" "+`"${0%/*}/`+d.CLI.Package+"/"+d.CLI.Entry+`"`)
    }
    if err:=os.Mkdir(dir,0755);err!=nil{return "",err}
    if err:=os.Chmod(dir,0755);err!=nil{return "",err}
    if d.BinaryPackage!=nil{return entry,downloadBinary(ctx,m,entry)}
    if m.Standalone{return entry,stageStandalone(ctx,m,entry)}
    if err:=stageArchive(ctx,m,stage);err!=nil{return "",err}
    target:=filepath.Join(dir,d.CLI.Entry)
    if platform.RootPath(target,false)!=nil{return "",ErrIsolation}
    st,err:=os.Stat(target);if err!=nil||st.Mode().Perm()&0001==0{return "",ErrIsolation}
    if target==entry{return entry,nil}
    return entry,writeLauncher(entry,`"${0%/*}/`+d.CLI.Entry+`"`)
}

func writeLauncher(path,command string)error{
    f,err:=os.OpenFile(path,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0700);if err!=nil{return err}
    defer f.Close()
    if _,err=io.WriteString(f,"#!/bin/sh\nexec "+command+" \"$@\"\n");err!=nil{return err}
    if err=f.Chmod(0755);err!=nil{return err}
    return f.Sync()
}

func installBundle(stage,dest,kind string)error{
    // The launcher becomes visible only after its private release tree exists.
    launcher:=filepath.Join(stage,"launch")
    if err:=writeLauncher(launcher,`"$0.runtime/node_modules/`+kind+`"`);err!=nil{return err}
    dir:=dest+".runtime"
    if err:=os.Mkdir(dir,0700);err!=nil{return err}
    committed:=false
    defer func(){if !committed{os.RemoveAll(dir)}}()
    if err:=os.Rename(filepath.Join(stage,"node_modules"),filepath.Join(dir,"node_modules"));err!=nil{return err}
    if err:=os.Chmod(dir,0755);err!=nil{return err}
    if err:=os.Link(launcher,dest);err!=nil{return err}
    committed=true;return nil
}

func stageStandalone(ctx context.Context,m binaryRelease,entry string)error{
    src,err:=registryResponse(ctx,m.Dist.Tarball);if err!=nil{return err};defer src.Close()
    return writeStandalone(src,m.Digest,entry)
}

func writeStandalone(src io.Reader,digest,entry string)error{
    file,err:=os.OpenFile(entry,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600);if err!=nil{return err}
    defer file.Close()
    if err=copyVerifiedCLI(file,src,digest);err!=nil{os.Remove(entry);return err}
    if err=file.Chmod(0755);err!=nil{return err}
    return file.Sync()
}

func copyVerifiedCLI(file io.Writer,src io.Reader,digest string)error{
    sum:=sha256.New()
    n,err:=io.Copy(io.MultiWriter(file,sum),io.LimitReader(src,MaxRuntimeBinarySize+1))
    if err!=nil{return err}
    if n==0||n>MaxRuntimeBinarySize||hex.EncodeToString(sum.Sum(nil))!=digest{return errors.New("CLI package checksum mismatch")}
    return nil
}

func stageArchive(ctx context.Context,m binaryRelease,stage string)error{
    var src io.ReadCloser
    var err error
    if m.Local!=""{src,err=os.Open(m.Local)}else{src,err=registryResponse(ctx,m.Dist.Tarball)}
    if err!=nil{return err};defer src.Close()
    file,err:=os.CreateTemp(stage,".archive-");if err!=nil{return err}
    defer os.Remove(file.Name());defer file.Close()
    if err=copyVerifiedCLI(file,src,m.Digest);err!=nil{return err}
    if _,err=file.Seek(0,0);err!=nil{return err}
    gz,err:=gzip.NewReader(file);if err!=nil{return err};defer gz.Close()
    return extractTree(io.LimitReader(gz,2<<30),stage,true)
}

func trustedNodeTools()(string,string,error){
    for _,dir:=range []string{"/usr/bin","/usr/local/bin","/opt/homebrew/bin"}{
        node:=filepath.Join(dir,"node")
        npm,err:=filepath.EvalSymlinks(filepath.Join(dir,"npm"))
        if err==nil&&platform.RootPath(node,false)==nil&&platform.RootPath(npm,false)==nil{return node,npm,nil}
    }
    return "","",errors.New("a system-owned Node.js and npm installation is required")
}

// Retain only the start of npm diagnostics. Never expose registry responses,
// local paths or arbitrary package messages to the caller.
type npmDiagnostic struct{prefix []byte}
func(d *npmDiagnostic)Write(p []byte)(int,error){
    d.prefix=append(d.prefix,p[:min(len(p),4096-len(d.prefix))]...)
    return len(p),nil
}

var nodeRange=regexp.MustCompile(`^[0-9. ~^<>=|*x-]{1,96}$`)
func(d *npmDiagnostic)failure(m binaryRelease)error{
    if strings.Contains(string(d.prefix),"code EBADENGINE"){
        if nodeRange.MatchString(m.Engines.Node){return errors.New("incompatible Node.js or npm version, package requires Node.js "+m.Engines.Node)}
        return errors.New("incompatible Node.js or npm version, check package engine requirements")
    }
    return errors.New("unprivileged npm install failed, check Node version and package access")
}

func stageNPM(ctx context.Context,d adapter.Definition,m binaryRelease,stage string)(string,error){
    node,npm,err:=trustedNodeTools();if err!=nil{return "",err}
    s,err:=newSandbox();if err!=nil{return "",err};defer os.RemoveAll(s.dir)
    cmd:=s.command(ctx,node,npm,"install","--prefix",s.dir,"--ignore-scripts","--no-fund","--no-audit","--engine-strict","--package-lock=true","--registry=https://registry.npmjs.org",d.CLI.Package+"@"+m.Version)
    var diagnostic npmDiagnostic
    cmd.Stderr=&diagnostic
    if err=cmd.Run();err!=nil{return "",diagnostic.failure(m)}
    archive:=s.dependencyArchive(ctx)
    pipe,err:=archive.StdoutPipe();if err!=nil{return "",err}
    if err=archive.Start();err!=nil{return "",err}
    err=extractDependencies(pipe,stage);pipe.Close();waitErr:=archive.Wait()
    if err!=nil{return "",err};if waitErr!=nil{return "",waitErr}
    // npm verifies every package using its integrity field. Also pin the
    // top-level package to exactly the release resolved before staging.
    lock:=filepath.Join(stage,"node_modules",".package-lock.json")
    if platform.RootPath(lock,false)!=nil{return "",ErrIsolation}
    f,err:=os.Open(lock);if err!=nil{return "",err};defer f.Close()
    var data struct{Packages map[string]struct{Version,Integrity,Resolved string}}
    if json.NewDecoder(io.LimitReader(f,16<<20)).Decode(&data)!=nil{return "",ErrIsolation}
    pkg:=data.Packages["node_modules/"+d.CLI.Package]
    if pkg.Version!=m.Version||pkg.Integrity!=m.Dist.Integrity||pkg.Resolved!=m.Dist.Tarball{return "",ErrIsolation}
    for _,dep:=range data.Packages{
        if !strings.HasPrefix(dep.Resolved,"https://registry.npmjs.org/")||!strings.HasPrefix(dep.Integrity,"sha512-"){return "",ErrIsolation}
    }
    return node,nil
}
