package main

import (
    "bufio"
    "context"
    "errors"
    "fmt"
    "os"
    "os/exec"
    "path/filepath"
    "regexp"
    "runtime"
    "sort"
    "strconv"
    "strings"
    "syscall"
    "time"

    "golang.org/x/term"
)

type poolUnit struct{
    path,unit,pid,binary string
    user,conflict bool
}

var serviceName=regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_@.-]*\.service$`)

func poolProcess(proc string)(poolUnit,bool){
    var u poolUnit
    st,err:=os.Stat(proc)
    if err!=nil||int(st.Sys().(*syscall.Stat_t).Uid)!=os.Geteuid(){return u,false}
    raw,err:=os.ReadFile(filepath.Join(proc,"cmdline"));if err!=nil{return u,false}
    args:=strings.Split(strings.TrimSuffix(string(raw),"\x00"),"\x00")
    if len(args)<3||args[1]!="consumer"||args[2]!="start"{return u,false}
    if len(args)==3{u.path,_=poolPath(nil)}else if len(args)==5&&args[3]=="--config"{
        u.path=args[4]
        if !filepath.IsAbs(u.path){
            dir,err:=os.Readlink(filepath.Join(proc,"cwd"));if err!=nil{return u,false}
            u.path=filepath.Join(dir,u.path)
        }
    }else{return u,false}
    u.path=filepath.Clean(u.path)
    u.pid=filepath.Base(proc)
    u.binary,err=os.Readlink(filepath.Join(proc,"exe"))
    if err!=nil||!filepath.IsAbs(u.binary){return u,true}
    groups,_:=os.ReadFile(filepath.Join(proc,"cgroup"))
    for _,line:=range strings.Split(string(groups),"\n"){
        if !strings.HasPrefix(line,"0::")&&!strings.Contains(line,":name=systemd:"){continue}
        unit:=filepath.Base(line)
        if serviceName.MatchString(unit){
            u.unit=unit
            u.user=strings.Contains(line,fmt.Sprintf("/user@%d.service/",os.Geteuid()))
        }
    }
    return u,true
}

func discoverPools()map[string]poolUnit{
    pools:=map[string]poolUnit{}
    add:=func(u poolUnit){
        if u.path==""{return}
        if old,ok:=pools[u.path];ok{
            if old.pid!=""&&u.pid!=""&&old.pid!=u.pid||old.unit!=""&&u.unit!=""&&(old.unit!=u.unit||old.user!=u.user){old.conflict=true}
            if old.conflict||old.pid!=""||u.pid==""&&u.unit==""{pools[u.path]=old;return}
        }
        pools[u.path]=u
    }
    home,_:=os.UserHomeDir()
    def,_:=poolPath(nil)
    paths:=[]string{def}
    for _,pattern:=range []string{filepath.Join(home,".local/share/agenux*/resource.json"),filepath.Join(home,".config/agenux*/resource.json"),"/var/lib/agenux-host/https.*/resource.json"}{
        found,_:=filepath.Glob(pattern);paths=append(paths,found...)
    }
    for _,path:=range paths{
        if _,err:=os.Lstat(gatewayPath(path));os.IsNotExist(err){continue}
        if st,err:=os.Lstat(path);err==nil&&st.Mode().IsRegular()&&int(st.Sys().(*syscall.Stat_t).Uid)==os.Geteuid(){add(poolUnit{path:path})}
    }
    if runtime.GOOS=="linux"{
        procs,_:=filepath.Glob("/proc/[0-9]*")
        for _,proc:=range procs{if u,ok:=poolProcess(proc);ok{add(u)}}
        // Keep explicitly configured user services discoverable after unbind.
        for _,dir:=range []string{filepath.Join(home,".config/systemd/user"),"/etc/systemd/system"}{
            files,_:=filepath.Glob(filepath.Join(dir,"*.service"))
            for _,file:=range files{
                st,e:=os.Lstat(file)
                if e!=nil||!st.Mode().IsRegular()||st.Size()>1<<20||!serviceName.MatchString(filepath.Base(file)){continue}
                raw,e:=os.ReadFile(file);if e!=nil{continue}
                for _,line:=range strings.Split(string(raw),"\n"){
                    if !strings.HasPrefix(line,"ExecStart="){continue}
                    args:=strings.Fields(strings.TrimPrefix(line,"ExecStart="))
                    if len(args)!=5||filepath.Base(args[0])!="agenux"||strings.Join(args[1:4]," ")!="consumer start --config"{continue}
                    path:=strings.ReplaceAll(args[4],"%h",home)
                    if !filepath.IsAbs(path){continue}
                    if st,e:=os.Lstat(path);e==nil&&int(st.Sys().(*syscall.Stat_t).Uid)==os.Geteuid(){
                        add(poolUnit{path:filepath.Clean(path),unit:filepath.Base(file),user:dir!="/etc/systemd/system"})
                    }
                }
            }
        }
    }
    return pools
}

func poolChoices(pools map[string]poolUnit,source string)[]string{
    var paths []string
    for path:=range pools{if source==""||gatewayPath(path)!=gatewayPath(source){paths=append(paths,path)}}
    sort.Strings(paths)
    return paths
}

func preferActive(paths []string,pools map[string]poolUnit)[]string{
    var active []string
    for _,path:=range paths{if pools[path].pid!=""{active=append(active,path)}}
    if len(active)>0{return active}
    return paths
}

func choosePool(paths []string,allowNew bool)(string,error){
    if len(paths)==0&&allowNew{return poolPath(nil)}
    if len(paths)==0{return "",errors.New("no Consumer found, specify --config FILE")}
    if len(paths)==1{return paths[0],nil}
    if !term.IsTerminal(int(os.Stdin.Fd()))||!term.IsTerminal(int(os.Stderr.Fd())){return "",errors.New("multiple Consumers found, specify --config FILE")}
    for i,path:=range paths{fmt.Fprintf(os.Stderr,"%d) %q\n",i+1,path)}
    fmt.Fprint(os.Stderr,"Select Consumer: ")
    line,err:=bufio.NewReaderSize(os.Stdin,64).ReadSlice('\n')
    n,e:=strconv.Atoi(strings.TrimSpace(string(line)))
    if err!=nil||e!=nil||n<1||n>len(paths){return "",errors.New("invalid selection")}
    return paths[n-1],nil
}

func(u poolUnit)ctl(args ...string)(string,error){
    if !serviceName.MatchString(u.unit){return "",errors.New("stop the unmanaged foreground Consumer before making changes")}
    if u.user{args=append([]string{"--user"},args...)}
    ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
    raw,err:=exec.CommandContext(ctx,"/usr/bin/systemctl",append(args,u.unit)...).Output()
    if err!=nil{return "",fmt.Errorf("systemctl failed for %s",u.unit)}
    return strings.TrimSpace(string(raw)),nil
}

func(u poolUnit)check()error{
    if u.conflict{return errors.New("multiple processes or units use this configuration")}
    if u.pid==""&&u.unit==""{return nil}
    pid,err:=u.ctl("show","-p","MainPID","--value");if err!=nil{return err}
    if u.pid==""{
        command,err:=u.ctl("show","-p","ExecStart","--value")
        if err!=nil||pid!="0"||!strings.Contains(command," consumer start --config "+u.path+" ;"){return errors.New("inactive service configuration changed")}
        return nil
    }
    if pid!=u.pid{return errors.New("Consumer must be the service MainPID")}
    return nil
}

func(u poolUnit)probe(idle bool)(string,error){
    if err:=u.check();err!=nil{return "",err}
    if u.pid==""{return "",nil}
    ctx,cancel:=context.WithTimeout(context.Background(),15*time.Second);defer cancel()
    script:="__name__='probe'\n"+consumerProbe+"\nprint(inspect(sys.argv[1],sys.argv[2],sys.argv[3]=='true',include_gateway=False))"
    data,err:=exec.CommandContext(ctx,"/usr/bin/python3","-I","-S","-c",script,u.pid,u.binary,strconv.FormatBool(idle)).Output()
    if err!=nil||len(strings.TrimSpace(string(data)))!=64{return "",errors.New("check Consumer health, active clients and pending tasks before retrying")}
    return strings.TrimSpace(string(data)),nil
}

func(u poolUnit)stop()error{
    if u.pid==""{return nil}
    if err:=u.check();err!=nil{return err}
    if _,err:=u.ctl("stop");err!=nil{return err}
    pid,err:=u.ctl("show","-p","MainPID","--value")
    if err!=nil||pid!="0"{return errors.New("could not verify Consumer stop")}
    return nil
}

func(u poolUnit)start(fingerprint string)error{
    if _,err:=u.ctl("start");err!=nil{return err}
    deadline:=time.Now().Add(25*time.Second)
    for time.Now().Before(deadline){
        pid,err:=u.ctl("show","-p","MainPID","--value")
        if err!=nil{return err}
        if live,ok:=poolProcess("/proc/"+pid);ok&&live.path==u.path&&live.unit==u.unit&&live.user==u.user{
            if u.binary!=""&&live.binary!=u.binary{return errors.New("Consumer binary changed")}
            if got,err:=live.probe(false);err==nil{
                if fingerprint!=""&&got!=fingerprint{return errors.New("service configuration or database identity changed")}
                return nil
            }
        }
        time.Sleep(time.Second)
    }
    return errors.New("Consumer did not become ready")
}
