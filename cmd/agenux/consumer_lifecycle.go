package main

import (
    consumerhttp "agenux-cli/internal/transport/https"
    "encoding/json"
    "errors"
    "fmt"
    "os"
    "path/filepath"
    "strings"
)

type lifecycleOptions struct{
    action,path,console,from string
    stdin,replace,json bool
}

func parseLifecycle(action string,args []string)(lifecycleOptions,error){
    opt:=lifecycleOptions{action:action}
    usage:=fmt.Errorf("see agenux consumer %s --help",action)
    bind:=action=="bind"||action=="rebind"
    for len(args)>0{
        flag:=args[0];args=args[1:]
        switch flag{
        case "--console","--config","--from":
            if len(args)==0||args[0]==""||strings.HasPrefix(args[0],"-"){return opt,usage}
            value:=args[0];args=args[1:]
            if flag=="--console"{
                if !bind||opt.console!=""||!consumerhttp.PrivateConsoleOrigin(value){return opt,usage}
                opt.console=value
                continue
            }
            path,err:=filepath.Abs(value);if err!=nil{return opt,err}
            if flag=="--config"&&opt.path==""&&path!=gatewayPath(path){opt.path=path;continue}
            if flag=="--from"&&action=="migrate"&&opt.from==""{
                if st,e:=os.Stat(path);e==nil&&st.IsDir(){path=filepath.Join(path,"resource.json")}
                if path==gatewayPath(path){path=filepath.Join(filepath.Dir(path),"resource.json")}
                opt.from=path;continue
            }
            return opt,usage
        case "--code-stdin":
            if !bind||opt.stdin{return opt,usage}
            opt.stdin=true
        case "--replace":
            if action!="bind"||opt.replace{return opt,usage}
            opt.replace=true
        case "--json":
            if action!="status"||opt.json{return opt,usage}
            opt.json=true
        default:return opt,usage
        }
    }
    if action=="bind"&&opt.console==""||action=="migrate"&&opt.from==""{return opt,usage}
    return opt,nil
}

type nodeAPI struct{
    bind nodeExchange
    call func(consumerhttp.Config,string,string)(consumerhttp.NodeState,error)
}

type poolStatus struct{
    Path string `json:"config"`
    Service string `json:"service,omitempty"`
    Running bool `json:"running"`
    Bound bool `json:"bound"`
    Console string `json:"console,omitempty"`
    Node *consumerhttp.NodeState `json:"node,omitempty"`
    Error string `json:"error,omitempty"`
}

func statusOf(u poolUnit,api nodeAPI)poolStatus{
    r:=poolStatus{Path:u.path,Service:u.unit,Running:u.pid!=""}
    if u.conflict{r.Error="multiple processes or units use this configuration";return r}
    if st,err:=os.Lstat(u.path);err!=nil||!st.Mode().IsRegular(){r.Error="missing service configuration";return r}
    g,raw,err:=gatewayBefore(gatewayPath(u.path),true)
    if err!=nil{r.Error=err.Error();return r}
    if raw==nil{r.Error="missing gateway.json";return r}
    if g.NodeID==""{return r}
    r.Console=consumerhttp.NodeOrigin(g.Config)
    r.Bound=true
    s,err:=api.call(g.Config,"status","")
    if err!=nil{r.Error=err.Error();r.Node=&consumerhttp.NodeState{NodeID:g.NodeID,Audience:g.Audience};return r}
    r.Node=&s
    return r
}

func(r poolStatus)summary()string{
    line:=fmt.Sprintf("%q  service=%q running=%t bound=%t",r.Path,r.Service,r.Running,r.Bound)
    if s:=r.Node;s!=nil{
        line+=fmt.Sprintf(" console=%s node=%s name=%q audience=%q online=%t ready=%d slots=%d tasks=%d pending=%t",r.Console,s.NodeID,s.Name,s.Audience,s.Online,s.Ready,s.Slots,s.Tasks,s.Pending)
    }
    if r.Error!=""{line+=fmt.Sprintf(" error=%q",r.Error)}
    return line
}

func consumerLifecycle(action string,args []string)error{
    opt,err:=parseLifecycle(action,args);if err!=nil{return err}
    api:=nodeAPI{bind:consumerhttp.BindNode,call:consumerhttp.NodeAction}
    pools:=discoverPools()
    paths:=poolChoices(pools,opt.from)
    if opt.path!=""{paths=[]string{opt.path}}
    if action=="status"{
        rows:=[]poolStatus{}
        failed:=false
        for _,path:=range paths{
            u:=pools[path];u.path=path
            r:=statusOf(u,api)
            rows=append(rows,r)
            if r.Error!=""{failed=true}
            if !opt.json{fmt.Println(r.summary())}
        }
        if opt.json{if err=json.NewEncoder(os.Stdout).Encode(rows);err!=nil{return err}}else if len(rows)==0{fmt.Println("No Consumer configurations found.")}
        if failed{return errors.New("one or more Consumer checks failed")}
        return nil
    }
    if opt.path==""{
        opt.path,err=choosePool(preferActive(paths,pools),action=="bind");if err!=nil{return err}
        fmt.Fprintf(os.Stderr,"Selected Consumer %q\n",opt.path)
    }
    for _,other:=range pools{
        if other.path!=opt.path&&gatewayPath(other.path)==gatewayPath(opt.path)&&(other.unit!=""||other.pid!=""){return errors.New("gateway belongs to another service configuration")}
        if opt.from!=""&&gatewayPath(other.path)==gatewayPath(opt.from)&&other.pid!=""{return errors.New("stop the source Consumer and wait until it is offline")}
    }
    u:=pools[opt.path];u.path=opt.path
    return runLifecycle(opt,u,os.Stdin,os.Stderr,api)
}
