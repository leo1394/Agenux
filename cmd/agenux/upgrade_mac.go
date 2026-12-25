package main

import (
    "bytes"
    "crypto/sha256"
    _ "embed"
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "path/filepath"
    "strings"
    "syscall"
)

//go:embed upgrade_mac.py
var macTransaction string

func macUnits(dir string)(bool,error){
    files,err:=os.ReadDir(dir)
    if err!=nil{return false,err}
    for _,entry:=range files{
        n:=entry.Name()
        if n=="dev.agenux.discovery.plist"||strings.HasPrefix(n,"dev.agenux.subsystem.")&&strings.HasSuffix(n,".plist"){return true,nil}
    }
    return false,nil
}

func brewPath(brew string,args ...string)(string,error){
    c:=exec.Command(brew,args...)
    c.Stderr=os.Stderr
    out,e:=c.Output()
    if e!=nil{return "",e}
    p:=strings.TrimSpace(string(out))
    if !filepath.IsAbs(p)||strings.ContainsAny(p,"\r\n"){return "",errors.New("invalid Homebrew path")}
    return p,nil
}

func upgradeHomebrewMac(brew,formula,root string)error{
    if os.Geteuid()==0{return errors.New("run agenux upgrade as the Homebrew owner, without sudo")}
    managed,e:=macUnits("/Library/LaunchDaemons")
    if e!=nil{return e}
    if !managed{
        c:=exec.Command(brew,"upgrade",formula)
        c.Stdin,c.Stdout,c.Stderr=os.Stdin,os.Stdout,os.Stderr
        return c.Run()
    }
    if formula!="leo1394/agenux/agenux"{return errors.New("managed macOS installations require leo1394/agenux/agenux")}
    lock,e:=os.Open(root)
    if e!=nil{return e}
    defer lock.Close()
    if syscall.Flock(int(lock.Fd()),syscall.LOCK_EX|syscall.LOCK_NB)!=nil{return errors.New("another Homebrew upgrade is in progress")}
    // Refresh just this tap, including when automatic Homebrew updates are disabled.
    tap,e:=brewPath(brew,"--repo","leo1394/agenux")
    if e!=nil{return e}
    git:=func(args ...string)*exec.Cmd{return exec.Command("/usr/bin/git",append([]string{"-C",tap},args...)...)}
    branch,e:=git("symbolic-ref","--short","HEAD").Output()
    if e!=nil||strings.TrimSpace(string(branch))!="master"{return errors.New("check out master in the Agenux Homebrew tap")}
    out,e:=git("status","--porcelain","--untracked-files=no").Output()
    if e!=nil||len(out)!=0{return errors.New("resolve local changes in the Agenux Homebrew tap before upgrading")}
    for _,step:=range []*exec.Cmd{git("fetch","--quiet","origin","refs/heads/master"),git("merge","--ff-only","--quiet","FETCH_HEAD"),exec.Command(brew,"upgrade",formula)}{
        step.Stdin,step.Stdout,step.Stderr=os.Stdin,os.Stdout,os.Stderr
        step.Env=append(os.Environ(),"HOMEBREW_NO_AUTO_UPDATE=1","HOMEBREW_NO_INSTALL_CLEANUP=1","HOMEBREW_NO_INSTALLED_DEPENDENTS_CHECK=1")
        if err:=step.Run();err!=nil{return fmt.Errorf("refresh Homebrew installation: %w",err)}
    }
    // Homebrew can leave the running executable in the previous keg.
    prefix,e:=brewPath(brew,"--prefix",formula)
    if e!=nil{return e}
    active,e:=filepath.EvalSymlinks(prefix)
    if e!=nil||filepath.Dir(active)!=root{return errors.New("cannot identify active Agenux keg")}
    v:=filepath.Base(active)
    if !installedRelease.MatchString(v)||strings.Contains(v,"-"){return errors.New("expected stable Agenux bottle")}
    versionOut,e:=exec.Command(filepath.Join(active,"bin/agenux"),"version").Output()
    if e!=nil||!bytes.HasPrefix(versionOut,[]byte("agenux version "+v+" ")){return errors.New("Homebrew version mismatch")}
    // The running process still embeds the previous release's migration code.
    // Keep the Cellar lock while the active CLI performs only the managed phase.
    return handoffMacUpgrade(active,lock)
}

func handoffMacUpgrade(active string,lock *os.File)error{
    c:=exec.Command(filepath.Join(active,"bin/agenux"),"upgrade","--sync-homebrew")
    c.ExtraFiles=[]*os.File{lock}
    c.Stdin,c.Stdout,c.Stderr=os.Stdin,os.Stdout,os.Stderr
    if err:=c.Run();err!=nil{return fmt.Errorf("Homebrew CLI %s installed, system upgrade incomplete. Fix the error and rerun agenux upgrade: %w",filepath.Base(active),err)}
    return nil
}

func syncActiveMacKeg(self,root string,syncServices func(string,string,string)error)error{
    if os.Geteuid()==0||filepath.Base(root)!="agenux"||filepath.Base(filepath.Dir(root))!="Cellar"{return errors.New("expected a Homebrew upgrade handoff")}
    lock:=os.NewFile(3,"agenux-cellar")
    if lock==nil{return errors.New("missing Homebrew upgrade lock")}
    defer lock.Close()
    held,err:=lock.Stat();if err!=nil{return errors.New("missing Homebrew upgrade lock")}
    cellar,err:=os.Stat(root)
    if err!=nil||!os.SameFile(held,cellar)||syscall.Flock(3,syscall.LOCK_EX|syscall.LOCK_NB)!=nil{return errors.New("invalid Homebrew upgrade lock")}
    brew,err:=exec.LookPath("brew");if err!=nil{return err}
    const formula="leo1394/agenux/agenux"
    prefix,err:=brewPath(brew,"--prefix",formula);if err!=nil{return err}
    active,err:=filepath.EvalSymlinks(prefix)
    if err!=nil||!installedRelease.MatchString(version)||strings.Contains(version,"-")||active!=filepath.Join(root,version)||self!=filepath.Join(active,"bin/agenux"){return errors.New("active Homebrew release changed during upgrade")}
    return syncServices(brew,formula,version)
}

func syncMacServices(brew,formula,v string)error{
    check:=systemCommand("/usr/bin/python3","-I","-S","-c",macTransaction,"check",v)
    var diagnostic bytes.Buffer
    check.Stdout,check.Stderr=os.Stdout,&diagnostic
    err:=check.Run()
    if err==nil{return nil}
    var exit *exec.ExitError
    if !errors.As(err,&exit){return fmt.Errorf("start launchd inspection (requires system Python 3): %w",err)}
    if exit.ExitCode()!=3{
        message:=strings.TrimSpace(diagnostic.String())
        if message!=""{return errors.New(strings.TrimPrefix(message,"Agenux macOS upgrade failed: "))}
        return fmt.Errorf("inspect launchd services: %w",err)
    }
    path,e:=brewPath(brew,"--cache","--force-bottle",formula)
    if e!=nil{return e}
    if _,e=os.Stat(path);os.IsNotExist(e){
        fetch:=exec.Command(brew,"fetch","--force-bottle",formula)
        fetch.Stdout,fetch.Stderr=os.Stdout,os.Stderr
        if e=fetch.Run();e!=nil{return e}
    }
    blob,e:=os.OpenFile(path,os.O_RDONLY|syscall.O_NONBLOCK,0)
    if e!=nil{return e}
    defer blob.Close()
    info,e:=blob.Stat()
    if e!=nil||!info.Mode().IsRegular()||info.Size()>128<<20{return errors.New("invalid cached Homebrew bottle")}
    fmt.Printf("Synchronizing system A2X and Discovery with Homebrew %s (administrator privileges required).\n",v)
    // Read the cache as the caller. The privileged process authenticates the bottle
    // independently and never imports or executes anything from the Homebrew prefix.
    loader:=fmt.Sprintf("import sys,hashlib\ns=sys.stdin.buffer.read(%d)\nif hashlib.sha256(s).hexdigest()!='%x':sys.exit('incomplete installer')\nexec(compile(s,'upgrade_mac.py','exec'))",len(macTransaction),sha256.Sum256([]byte(macTransaction)))
    c:=systemCommand("/usr/bin/sudo","--","/usr/bin/env","-i","PATH=/usr/bin:/bin:/usr/sbin:/sbin","HOME=/var/root","LC_ALL=C","/usr/bin/python3","-I","-S","-u","-c",loader,"apply",v)
    c.Stdin=io.MultiReader(strings.NewReader(macTransaction),blob)
    c.Stdout,c.Stderr=os.Stdout,os.Stderr
    return c.Run()
}
