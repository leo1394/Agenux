package execution

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/platform"
    "errors"
    "os"
    "path/filepath"
    "strings"
    "syscall"
)

// Some CLIs require a positional prompt. A PID namespace hides the host
// from the worker, but not the worker's argv from other host users.
func privateProc(mounts string)bool{
    for _,line:=range strings.Split(mounts,"\n"){
        cols:=strings.Fields(line)
        if len(cols)<4||cols[1]!="/proc"||cols[2]!="proc"{continue}
        for _,s:=range strings.Split(cols[3],","){
            if s=="hidepid=2"||s=="hidepid=invisible"{return true}
        }
    }
    return false
}

func(rt TextRuntime)checkHeadless()error{
    d:=adapter.Lookup(rt.Agent)
    if os.Geteuid()==0||d.Application().Mode!=adapter.HeadlessCLI{return ErrIsolation}
    if d.CLI.PromptArgument(){
        mounts,err:=os.ReadFile("/proc/mounts")
        if err!=nil||!privateProc(string(mounts)){return errors.New("positional CLI prompts require a private host procfs (hidepid=2)")}
    }
    path:=rt.ProviderProxySocket
    if filepath.Clean(path)!=path||platform.RootPath(filepath.Dir(path),true)!=nil||platform.RootPath(rt.CAFile,false)!=nil{return ErrIsolation}
    st,err:=os.Lstat(path)
    if err!=nil||st.Mode()&os.ModeSocket==0||st.Sys().(*syscall.Stat_t).Uid!=0||st.Mode().Perm()&0007!=0{return ErrIsolation}
    if _,_,err=rt.programMount();err!=nil{return err}
    return checkSandbox()
}

// Mount the selected immutable runtime, including files beside package
// launchers. Never expose the parent directory of a standalone executable.
func(rt TextRuntime)programMount()(string,string,error){
    if platform.RootPath(rt.entry,false)!=nil{return "","",ErrIsolation}
    dir:=filepath.Dir(rt.entry)
    if filepath.Base(dir)!="node_modules"||filepath.Base(rt.entry)!=rt.Agent{
        dir=rt.entry+".runtime/node_modules"
        if _,err:=os.Lstat(dir);os.IsNotExist(err){return rt.entry,"/runtime/"+rt.Agent,nil}
    }
    if platform.RootPath(filepath.Join(dir,rt.Agent),false)!=nil{return "","",ErrIsolation}
    return dir,"/runtime",nil
}

func(rt TextRuntime)headlessSandbox(plan adapter.TextLaunch)([]string,error){
    if err:=rt.checkHeadless();err!=nil{return nil,err}
    self,err:=os.Executable();if err!=nil{return nil,err}
    src,dest,err:=rt.programMount();if err!=nil{return nil,err}
    if plan.Executable!="/runtime/"+rt.Agent{return nil,ErrIsolation}
    return []string{"--unshare-all","--die-with-parent","--new-session","--clearenv","--cap-drop","ALL",
        "--ro-bind",self,"/worker","--ro-bind",src,dest,"--ro-bind",rt.ProviderProxySocket,"/provider.sock",
        "--ro-bind",rt.CAFile,"/ca.pem","--ro-bind","/usr/bin","/usr/bin","--ro-bind","/usr/lib","/usr/lib",
        "--ro-bind-try","/usr/lib64","/usr/lib64","--ro-bind-try","/usr/local/bin/node","/usr/local/bin/node",
        "--symlink","usr/bin","/bin","--symlink","usr/lib","/lib","--symlink","usr/lib64","/lib64",
        "--tmpfs","/tmp","--tmpfs","/home","--tmpfs","/work","--proc","/proc","--dev","/dev","--chdir","/work",
        "--setenv","HOME","/home","--setenv","PATH","/usr/bin:/usr/local/bin","--setenv","LANG","C.UTF-8"},nil
}
