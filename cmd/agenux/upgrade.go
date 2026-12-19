package main

import (
    "agenux-cli/internal/deployment"
    "agenux-cli/internal/execution"
    _ "embed"
    "errors"
    "fmt"
    "os"
    "os/exec"
    "path/filepath"
    "regexp"
    "strings"
    "runtime"
    "syscall"
)

func upgradeCLI(self string,args []string) error {
    if len(args)==1 && (args[0]=="--help" || args[0]=="-h") {
        fmt.Println("Usage: agenux upgrade\nUpgrade the installed CLI via Homebrew, the Linux installer or the managed Linux A2X deployment.")
        return nil
    }
    if len(args)!=0 {return errors.New("usage: agenux upgrade")}
    resolved,err:=filepath.EvalSymlinks(self)
    if err!=nil{return err}
    release:=filepath.Dir(filepath.Dir(resolved))
    root:=filepath.Dir(release)
    var cmd *exec.Cmd
    if filepath.Base(root)=="agenux" && filepath.Base(filepath.Dir(root))=="Cellar" {
        brew,err:=exec.LookPath("brew")
        if err!=nil{return err}
        output,err:=exec.Command(brew,"list","--formula","--full-name").Output()
        if err!=nil{return fmt.Errorf("list installed Homebrew formulae: %w",err)}
        for _,formula:=range strings.Fields(string(output)){
            if formula!="agenux" && !strings.HasSuffix(formula,"/agenux"){continue}
            cellar,err:=exec.Command(brew,"--cellar",formula).Output()
            if err!=nil{return err}
            dir,err:=filepath.EvalSymlinks(strings.TrimSpace(string(cellar)))
            if err==nil && dir==root {cmd=exec.Command(brew,"upgrade",formula);break}
        }
        if cmd==nil{return errors.New("Homebrew could not identify the formula owning this executable")}
    }else if filepath.Base(root)=="agenux" && filepath.Base(filepath.Dir(root))=="lib" {
        current,err:=filepath.EvalSymlinks(filepath.Join(root,"current","bin","agenux"))
        if err!=nil || current!=resolved{return errors.New("run upgrade from the active installation")}
        return upgradeLinux(root,release,resolved)
    }else{return errors.New("source or unmanaged installation: update and rebuild using the original installation method")}
    cmd.Stdin,cmd.Stdout,cmd.Stderr=os.Stdin,os.Stdout,os.Stderr
    return cmd.Run()
}

//go:embed upgrade_managed.py
var managedUpgrade string

var installedRelease=regexp.MustCompile(`^([0-9]+\.[0-9]+\.[0-9]+)(-[a-f0-9]{64})?$`)
var stableTag=regexp.MustCompile(`^https://github\.com/leo1394/(?i:agenux)/releases/tag/v([0-9]+\.[0-9]+\.[0-9]+)$`)

func newerCLI(active,latest string)bool{
    a,b:=strings.Split(active,"."),strings.Split(latest,".")
    for i:=range a{
        x,y:=strings.TrimLeft(a[i],"0"),strings.TrimLeft(b[i],"0")
        if len(x)!=len(y){return len(x)<len(y)}
        if x!=y{return x<y}
    }
    return false
}

func systemCommand(path string,args ...string)*exec.Cmd{
    c:=exec.Command(path,args...)
    c.Dir="/"
    c.Env=[]string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin","HOME=/root","LC_ALL=C"}
    return c
}

func upgradeLinux(root,release,self string)error{
    parts:=installedRelease.FindStringSubmatch(filepath.Base(release))
    if runtime.GOOS!="linux"||parts==nil||self!=filepath.Join(release,"bin","agenux"){return errors.New("unrecognized Linux installation")}
    info,err:=os.Stat(root);if err!=nil{return err}
    owner:=info.Sys().(*syscall.Stat_t).Uid
    prefix:=filepath.Dir(filepath.Dir(root))
    script:=filepath.Join(release,"install.sh")
    var cmd *exec.Cmd
    if owner!=0{
        if uint32(os.Geteuid())!=owner{return errors.New("run agenux upgrade as the installation owner")}
        if parts[2]==""{return errors.New("user installation is missing the standalone release digest")}
        if _,err=os.Stat(script);err!=nil{return fmt.Errorf("missing Linux installer: %w",err)}
        cmd=exec.Command("bash",script,"--prefix",prefix)
    }else{
        if execution.ValidateAdministratorPath(self,false)!=nil{return errors.New("unsafe system installation path")}
        // Repeat discovery after sudo. No user-provided archive, URL or
        // configuration is accepted by the privileged process.
        check:=systemCommand("/usr/bin/curl","-q","-fsSL","--proto","=https","--proto-redir","=https","--max-time","30","-o","/dev/null","-w","%{url_effective}","https://github.com/leo1394/agenux/releases/latest")
        check.Stderr=os.Stderr
        out,e:=check.Output();if e!=nil{return fmt.Errorf("check latest Agenux release: %w",e)}
        tag:=stableTag.FindStringSubmatch(string(out))
        if tag==nil{return errors.New("unexpected GitHub release URL")}
        if !newerCLI(parts[1],tag[1]){fmt.Printf("Agenux %s is current or newer than %s.\n",parts[1],tag[1]);return nil}
        if os.Geteuid()!=0{
            fmt.Printf("Upgrade system installation %s from %s to %s (administrator privileges required).\n",prefix,parts[1],tag[1])
            cmd=exec.Command("/usr/bin/sudo","--",self,"upgrade")
        }else{
            _,statErr:=os.Stat("/var/lib/agenux-deployment")
            if statErr!=nil&&!os.IsNotExist(statErr){return statErr}
            if parts[2]==""||prefix=="/usr/local"&&statErr==nil{
                lock,e:=deployment.OpenSystemSSH();if e!=nil{return e}
                defer lock.File.Close()
                cmd=systemCommand("/usr/bin/python3","-I","-S","-c",managedUpgrade,release,tag[1],runtime.GOARCH)
            }else{
                if execution.ValidateAdministratorPath(script,false)!=nil{return errors.New("unsafe system installer")}
                cmd=systemCommand("/bin/bash",script,"--prefix",prefix)
            }
        }
    }
    cmd.Stdin,cmd.Stdout,cmd.Stderr=os.Stdin,os.Stdout,os.Stderr
    return cmd.Run()
}
