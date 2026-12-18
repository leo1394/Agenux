package execution

import (
    "agenux-cli/internal/adapter"
    "context"
    "os/exec"
    "strings"
    "path/filepath"
    "os"
    "strconv"
    "golang.org/x/sys/unix"
)

func checkSandbox()error{
    _,err:=exec.LookPath("/usr/bin/bwrap")
    return err
}

// Each turn gets a new filesystem and process namespace. Only the operator's
// selected read-only instance runtime and system dependencies are mounted.
func(rt TextRuntime)sandbox(ctx context.Context,input adapter.ModelInput,emit func(string)error)error{
    d:=adapter.Lookup(rt.Agent)
    if d.Application().Mode==adapter.RestrictedGateway{return rt.codexTurn(ctx,input.History,emit)}
    plan,err:=d.LaunchInput(rt.Model,input);if err!=nil{return err}
    if rt.Instance==""||!filepath.IsAbs(rt.entry)||len(plan.Args)==0||plan.Args[0]!=plan.Executable||!filepath.IsAbs(plan.Executable){return ErrIsolation}
    var args []string
    if d.Application().Mode==adapter.HeadlessCLI{
        args,err=rt.headlessSandbox(plan)
        if err!=nil{return err}
        plan.Args=[]string{"/worker","consumer","headless-worker",rt.Agent,rt.Model}
    }else{
        args,err=rt.nativeMounts(plan);if err!=nil{return err}
    }
    var handles []*os.File
    for _,file:=range plan.Files{
        fd,err:=unix.MemfdCreate("agenux-input",unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
        if err!=nil{return err}
        f:=os.NewFile(uintptr(fd),"input");defer f.Close()
        if _,err=f.Write(file.Data);err!=nil{return err}
        if _,err=f.Seek(0,0);err!=nil{return err}
        if _,err=unix.FcntlInt(f.Fd(),unix.F_ADD_SEALS,unix.F_SEAL_WRITE|unix.F_SEAL_SHRINK|unix.F_SEAL_GROW|unix.F_SEAL_SEAL);err!=nil{return err}
        args=append(args,"--ro-bind-data",strconv.Itoa(3+len(handles)),file.Path)
        handles=append(handles,f)
    }
    args=append(args,"--")
    args=append(args,plan.Args...)
    child,cancel:=context.WithCancel(ctx)
    defer cancel()
    cmd:=exec.CommandContext(child,"/usr/bin/bwrap",args...)
    cmd.Env=[]string{"PATH=/usr/bin:/bin"}
    cmd.ExtraFiles=handles
    return runApplication(child,cancel,cmd,d,plan,emit)
}

func(rt TextRuntime)nativeMounts(plan adapter.TextLaunch)([]string,error){
    args:=[]string{"--unshare-all","--share-net","--die-with-parent","--new-session","--clearenv",
        "--ro-bind","/usr","/usr","--symlink","usr/bin","/bin","--symlink","usr/lib","/lib","--symlink","usr/lib64","/lib64",
        "--ro-bind","/etc/ssl/certs","/etc/ssl/certs","--ro-bind","/etc/resolv.conf","/etc/resolv.conf",
        "--tmpfs","/home","--tmpfs","/tmp","--proc","/proc","--dev","/dev",
        "--chdir","/home","--setenv","HOME","/home","--setenv","PATH","/usr/bin","--setenv","LANG","C.UTF-8"}
    executable:=rt.entry
    if plan.Packages!=""{
        if !filepath.IsAbs(plan.Packages)||!filepath.IsAbs(rt.bunExecutable)||!strings.HasSuffix(rt.entry,"/node_modules/"+adapter.PiCLIPath){return nil,ErrIsolation}
        executable=rt.bunExecutable
        packages:=strings.TrimSuffix(rt.entry,"/"+adapter.PiCLIPath)
        args=append(args,"--ro-bind",packages,plan.Packages)
    }
    args=append(args,"--ro-bind",executable,plan.Executable)
    for _,pair:=range plan.Env{args=append(args,"--setenv",pair[0],pair[1])}
    return args,nil
}
