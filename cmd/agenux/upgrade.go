package main

import (
    "errors"
    "fmt"
    "os"
    "os/exec"
    "path/filepath"
    "regexp"
    "strings"
)

func upgradeCLI(self string,args []string) error {
    if len(args)==1 && (args[0]=="--help" || args[0]=="-h") {
        fmt.Println("Usage: agenux upgrade\nUpgrade the installed CLI using its owning Homebrew formula or Linux installer.")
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
        if !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+-[a-f0-9]{64}$`).MatchString(filepath.Base(release)){return errors.New("unrecognized standalone release")}
        script:=filepath.Join(release,"install.sh")
        if _,err=os.Stat(script);err!=nil{return errors.New("rerun the official install.sh with the original --prefix to upgrade this older installation")}
        cmd=exec.Command("bash",script,"--prefix",filepath.Dir(filepath.Dir(root)))
    }else{return errors.New("source or unmanaged installation: update and rebuild using the original installation method")}
    cmd.Stdin,cmd.Stdout,cmd.Stderr=os.Stdin,os.Stdout,os.Stderr
    return cmd.Run()
}
