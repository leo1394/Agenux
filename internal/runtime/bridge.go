package agentruntime

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/platform"
    "context"
    "errors"
    "fmt"
    "os"
    "path/filepath"
    "strings"
    "time"
)

func(r RuntimeRevisions) probe(ctx context.Context,s sandbox,entry,version string)error{
    output,err:=s.command(ctx,r.Native.Executable,entry,"--version").Output()
    if err!=nil||strings.TrimSpace(string(output))!=version{return errors.New("staged runtime failed its version check")}
    // Read a disposable existing JSONL without opening a real user's history.
    history:=filepath.Join(s.dir,"history.jsonl")
    spec:=adapter.Lookup(r.Native.Type).Package
    encoded,err:=spec.History(s.dir);if err!=nil{return err}
    create:=s.command(ctx,"/bin/sh","-c","umask 077; cat > history.jsonl")
    create.Stdin=strings.NewReader(string(encoded)+"\n")
    if err=create.Run();err!=nil{return err}
    probe,cancel:=context.WithTimeout(ctx,20*time.Second);defer cancel()
    cmd:=s.command(probe,r.Native.Executable,spec.ProbeArgs(entry,r.Native.Bridge,history)...)
    cmd.Env=append(cmd.Env,spec.ProbeEnvironment(s.dir)...)
    stdin,err:=cmd.StdinPipe();if err!=nil{return err};defer stdin.Close()
    stdout,err:=cmd.StdoutPipe();if err!=nil{return err}
    if err=cmd.Start();err!=nil{return err};defer func(){cancel();cmd.Wait()}()
    return spec.Verify(stdin,stdout)
}
func(r RuntimeRevisions) Upgrade(ctx context.Context,version string,check bool)error{
    return r.upgradeBridge(ctx,version,check,false,false)
}
func(r RuntimeRevisions) UpgradeBridgePinned(ctx context.Context,version string,check bool)error{
    return r.upgradeBridge(ctx,version,check,false,true)
}
func(r RuntimeRevisions) upgradeBridge(ctx context.Context,version string,check,auto,pin bool)error{
    spec:=adapter.Lookup(r.Native.Type).Package
    if spec.Name==""||!semanticVersion.MatchString(version){return errors.New("expected resolved bridge version")}
    lock,err:=r.changeLock();if err!=nil{return err};defer lock.Close()
    selection,err:=r.selection();if err!=nil{return err}
    active:=r.version(selection.Active)
    if auto{
        if on,e:=r.autoEnabled();e!=nil||!on{return e}
        if order,e:=upgradeOrder(adapter.Lookup(r.Native.Type),active,version);e!=nil||order<=0{return e}
    }
    if active==version&&!check{if pin{return r.setAuto(false)};return nil}
    if !spec.Compatible(active,version){return errors.New("runtime major version change or unknown baseline: schedule an offline migration")}

    sandbox,err:=newSandbox();if err!=nil{return err};defer os.RemoveAll(sandbox.dir)
    if active == version {
        if selection.Active != deployedVersion {
            if err := verifyRuntimeTree(filepath.Join(r.Root, version)); err != nil { return err }
        }
        return r.probe(ctx, sandbox, r.entry(selection.Active), version)
    }
    dest:=filepath.Join(r.Root,version)
    if _,err=os.Lstat(dest);os.IsNotExist(err){
        stage,err:=os.MkdirTemp(r.Root,".stage-");if err!=nil{return err};defer os.RemoveAll(stage)
        if err=r.stageBridge(ctx,sandbox,stage,version);err!=nil{return err}
        if check{return nil}
        if err=os.Rename(stage,dest);err!=nil{return err}
    }else if err!=nil{return err}else{
        if err=verifyRuntimeTree(dest);err!=nil{return err}
        if err=r.probe(ctx,sandbox,r.entry(version),version);err!=nil{return err}
    }
    if check{return nil}
    if err=ctx.Err();err!=nil{return err}
    if pin{if err=r.setAuto(false);err!=nil{return err}}
    return r.activate(selection.Active,version)
}

func(r RuntimeRevisions)stageBridge(ctx context.Context,sandbox sandbox,stage,version string)error{
    spec:=adapter.Lookup(r.Native.Type).Package
    var err error
    cmd:=sandbox.command(ctx,r.Native.Executable,spec.InstallArgs(version)...)
    if err=cmd.Run();err!=nil{return fmt.Errorf("install %s %s as nobody: %w",spec.Name,version,err)}
    tarCmd:=sandbox.dependencyArchive(ctx);pipe,err:=tarCmd.StdoutPipe();if err!=nil{return err}
    if err=tarCmd.Start();err!=nil{return err};err=extractDependencies(pipe,stage);pipe.Close();waitErr:=tarCmd.Wait();if err!=nil{return err};if waitErr!=nil{return waitErr}
    if err=os.Chmod(stage,0755);err!=nil{return err}
    digest,err:=treeDigest(stage);if err!=nil{return err};if err=AtomicRuntimeFile(filepath.Join(stage,"tree.sha256"),[]byte(digest));err!=nil{return err}
    if err=r.probe(ctx,sandbox,filepath.Join(stage,spec.Entry),version);err!=nil{return err}
    return nil
}

// InstallBridge uses the same unprivileged package installation and probe as
// upgrades, but does not require a deployed selector on a new machine.
func InstallBridge(ctx context.Context,n adapter.Profile,dest string)error{
    if os.Geteuid()!=0||!filepath.IsAbs(dest)||filepath.Clean(dest)!=dest||!adapter.Lookup(n.Type).UsesBridge(){return ErrIsolation}
    for _,file:=range []string{n.Executable,n.Bridge}{if platform.RootPath(file,false)!=nil{return ErrIsolation}}
    if platform.RootPath(filepath.Dir(dest),true)!=nil{return ErrIsolation}
    if _,err:=os.Lstat(dest);!os.IsNotExist(err){return ErrIsolation}
    version,err:=adapter.Lookup(n.Type).Package.Resolve(ctx,"latest");if err!=nil{return err}
    sandbox,err:=newSandbox();if err!=nil{return err};defer os.RemoveAll(sandbox.dir)
    stage,err:=os.MkdirTemp(filepath.Dir(dest),".stage-");if err!=nil{return err};defer os.RemoveAll(stage)
    r:=RuntimeRevisions{Native:n}
    if err=r.stageBridge(ctx,sandbox,stage,version);err!=nil{return err}
    return os.Rename(stage,dest)
}
