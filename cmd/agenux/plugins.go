package main

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/extension"
    "bytes"
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "path/filepath"
    "strconv"
    "strings"
    "syscall"
    "text/tabwriter"
    "time"
)

type pluginOptions struct{
    instance,local,market string
    all,json,tree bool
    request extension.Request
}
var pluginUsage=errors.New("invalid plugin arguments; see agenux plugins --help")

func parsePlugin(args []string,instance string)(pluginOptions,error){
    o:=pluginOptions{instance:instance}
    if len(args)==0{return o,pluginUsage}
    o.request.Action=args[0]
    var values []string
    var named string
    for i:=1;i<len(args);i++{
        switch args[i]{
        case "--json":o.json=true
        case "--all":o.all=true
        case "--tree":o.tree=true
        case "--name","--type","--marketplace":
            flag:=args[i];i++
            if i==len(args)||args[i]==""||strings.HasPrefix(args[i],"-"){return o,pluginUsage}
            switch flag{
            case "--type":
                if o.request.Type!=""{return o,pluginUsage}
                o.request.Type=strings.ToLower(args[i]);if !extension.ValidType(o.request.Type){return o,pluginUsage}
            case "--name":if named!=""{return o,pluginUsage};named=args[i]
            case "--marketplace":o.market=args[i]
            }
        case "-i","--instance","--skill":
            flag:=args[i];i++
            if i==len(args)||args[i]==""||strings.HasPrefix(args[i],"-"){return o,pluginUsage}
            if flag=="--skill"{
                if o.request.Name!=""{return o,pluginUsage};o.request.Name=args[i]
            }else{
                if o.instance!=""{return o,pluginUsage};o.instance=args[i]
            }
        default:
            if strings.HasPrefix(args[i],"-"){return o,pluginUsage}
            values=append(values,args[i])
        }
    }
    if o.all&&o.instance!=""||o.instance!=""&&(!instanceNamePattern.MatchString(o.instance)||o.instance=="discover")||o.request.Name!=""&&args[0]!="install"{return o,pluginUsage}
    if named!=""&&args[0]!="install"||o.market!=""&&args[0]!="search"||o.tree&&args[0]!="list"&&args[0]!="info"{return o,pluginUsage}
    switch args[0]{
    case "search":
        if len(values)==0||o.all||o.instance!=""{return o,pluginUsage}
        o.request.Source=strings.Join(values," ")
    case "list":if len(values)!=0{return o,pluginUsage}
    case "install":
        if len(values)!=1{return o,pluginUsage}
        switch{
        case o.request.Name!="":
            if named!=""||o.request.Type!=""&&o.request.Type!="skill"{return o,pluginUsage}
            o.request.Type="skill";o.request.Source=strings.TrimSuffix(strings.TrimPrefix(values[0],"https://github.com/"),".git")
        case named!="":
            if o.request.Type!="mcp"&&o.request.Type!="plugin"{return o,pluginUsage}
            o.request.Name=named;o.request.Source=values[0]
        case strings.HasPrefix(values[0],"https://github.com/")&&strings.Contains(values[0],"/tree/"):
            name,_,_,_:=extension.SkillTree(values[0])
            if name==""||o.request.Type!=""&&o.request.Type!="skill"{return o,pluginUsage}
            o.request.Type="skill";o.request.Name=name;o.request.Source=values[0]
        case extension.MarketplaceName(values[0])!="":
            if o.request.Type!=""&&o.request.Type!="plugin"{return o,pluginUsage}
            o.request.Type="plugin";o.request.Name=extension.MarketplaceName(values[0]);o.request.Source=values[0]
        case o.request.Type=="app"&&!strings.Contains(values[0],"/"):
            o.request.Name=values[0];o.request.Source=values[0]
        case strings.Contains(values[0],"://"):return o,pluginUsage
        default:o.local=values[0]
        }
    case "remove","update","enable","disable","info":
        if len(values)!=1{return o,pluginUsage};o.request.Name=values[0]
    default:return o,pluginUsage
    }
    if o.instance==""&&!o.all{o.instance="default"}
    return o,nil
}

func pluginWorker(args []string)error{
    if os.Geteuid()==0||len(args)!=1{return pluginUsage}
    if args[0]=="pack"{
        req,err:=extension.Local(".");if err!=nil{return err}
        return json.NewEncoder(os.Stdout).Encode(req)
    }
    var req extension.Request
    if err:=json.NewDecoder(io.LimitReader(os.Stdin,14000000)).Decode(&req);err!=nil{return err}
    ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
    rows,err:=extension.Plugins(ctx,os.Getenv("HOME"),args[0],os.Getenv("AGENUX_PLUGIN_CONFIG"),req,extension.Fetch);if err!=nil{return err}
    return json.NewEncoder(os.Stdout).Encode(rows)
}

func runPluginWorker(self,mode,dir,config string,uid,gid uint32,req extension.Request,out any)error{
    if uid==0||gid==0{return execution.ErrIsolation}
    ctx,cancel:=context.WithTimeout(context.Background(),100*time.Second);defer cancel()
    raw,err:=json.Marshal(req);if err!=nil{return err}
    cmd:=exec.CommandContext(ctx,self,"plugin-worker",mode)
    cmd.Dir=dir;cmd.Env=[]string{"HOME="+dir,"PATH=/usr/bin:/bin"}
    if config!=""{cmd.Env=append(cmd.Env,"AGENUX_PLUGIN_CONFIG="+config)}
    cmd.SysProcAttr=&syscall.SysProcAttr{Credential:&syscall.Credential{Uid:uid,Gid:gid,Groups:[]uint32{}}}
    cmd.Stdin=bytes.NewReader(raw);cmd.Stderr=os.Stderr
    data,err:=cmd.Output();if err!=nil{return err}
    return json.Unmarshal(data,out)
}

type pluginTarget struct{dir,kind,config string;uid,gid uint32}
func pluginProfile(c candidateDeployment,uid uint32)(pluginTarget,error){
    var empty pluginTarget
    principal:=""
    if c.RuntimeOnly&&len(c.Principals)==1{principal=c.Principals[0].ID}else{
        for _,a:=range c.Allowed{if a.UID==uid{for _,p:=range c.Principals{if p.UID==uid&&p.Username==a.Name{principal=p.ID}}}}
    }
    if principal==""{return empty,errors.New("no execution profile for invoking administrator")}
    policy,err:=execution.LoadIsolatedPolicy(c.Policy);if err!=nil{return empty,fmt.Errorf("load execution policy: %w",err)}
    _,_,_,profiles,err:=policy.DeploymentProfiles();if err!=nil{return empty,err}
    if err=verifyProductionPins(c,profiles);err!=nil{return empty,err}
    for _,p:=range profiles{
        if p.Principal==principal&&p.Native.Type==c.Core.AgentType&&adapter.Lookup(p.Native.Type).Skills{
            dir,kind,e:=policy.AdminPluginLocation(principal,uid);if e!=nil{return empty,fmt.Errorf("validate plugin storage: %w",e)}
            return pluginTarget{dir,kind,execution.PluginConfig(p.Native),p.UID,p.GID},nil
        }
    }
    return empty,execution.ErrIsolation
}

type pluginRow struct{
    Instance string `json:"instance"`
    Agent string `json:"agent"`
    extension.Plugin
}

func pluginLabel(kind string)string{
    return map[string]string{"skill":"Skill","plugin":"Plugin","app":"App","mcp":"MCP"}[kind]
}

func pluginCommand(self string,args []string,out io.Writer,legacy bool)error{
    o,err:=parsePlugin(args,os.Getenv("AGENUX_INSTANCE"));if err!=nil{return err}
    key:="plugins"
    if legacy{
        if o.request.Type!=""&&o.request.Type!="skill"||o.market!=""{return pluginUsage}
        key="skills";o.request.Type="skill"
    }
    table:=tabwriter.NewWriter(out,0,0,2,' ',0)
    if o.request.Action=="search"{
        var rows []extension.Skill
        kind:="skill"
        if o.market!=""{
            if o.request.Type!=""&&o.request.Type!="plugin"{return pluginUsage}
            kind="plugin";links,e:=extension.SearchMarketplace(context.Background(),o.market,o.request.Source,extension.Fetch);if e!=nil{return e}
            rows=[]extension.Skill{}
            for _,link:=range links{_,name,_:=strings.Cut(link,"#");rows=append(rows,extension.Skill{Name:name,Source:link})}
        }else{
            if o.request.Type!=""&&o.request.Type!="skill"{return errors.New("search supports skills.sh or --marketplace OWNER/REPO")}
            rows,err=extension.Search(context.Background(),o.request.Source,extension.Fetch);if err!=nil{return err}
        }
        if o.json{
            if legacy{return json.NewEncoder(out).Encode(map[string]any{key:rows})}
            matches:=[]map[string]string{}
            for _,row:=range rows{matches=append(matches,map[string]string{"name":row.Name,"source":row.Source,"type":kind})}
            return json.NewEncoder(out).Encode(map[string]any{key:matches})
        }
        fmt.Fprintln(table,"NAME\tTYPE\tSOURCE")
        for _,row:=range rows{fmt.Fprintf(table,"%s\t%s\t%s\n",row.Name,pluginLabel(kind),row.Source)}
        return table.Flush()
    }
    if os.Geteuid()!=0{return errors.New("use sudo to manage system instance plugins")}
    uid,err:=strconv.ParseUint(os.Getenv("SUDO_UID"),10,32);if err!=nil||uid==0{return errors.New("original sudo identity required")}
    if o.local!=""{
        gid,e:=strconv.ParseUint(os.Getenv("SUDO_GID"),10,32);if e!=nil{return e}
        dir,e:=filepath.Abs(o.local);if e!=nil{return e}
        if st,e:=os.Stat(dir);e!=nil||!st.IsDir(){return errors.New("expected a local plugin directory")}
        var local extension.Request
        if e=runPluginWorker(self,"pack",dir,"",uint32(uid),uint32(gid),extension.Request{},&local);e!=nil{return e}
        if local.Action!="install"||o.request.Type!=""&&local.Type!=o.request.Type{return errors.New("plugin type does not match the local manifest")}
        o.request=local
    }
    reader:=hostManagementReader()
    names:=[]string{o.instance}
    if o.all{
        instances,e:=reader.rows();if e!=nil{return e}
        names=nil
        for _,row:=range instances{
            if row.Agent!=nil&&(!adapter.Lookup(*row.Agent).Skills||!extension.Compatible(*row.Agent,o.request)){continue}
            names=append(names,row.Name)
        }
        if len(names)==0{return errors.New("no compatible system instances")}
    }
    rows:=[]pluginRow{}
    var failures []error
    for _,name:=range names{
        e:=func()error{
            base,_,_,e:=reader.paths(name);if e!=nil{return e}
            c,e:=readCandidateDeployment(filepath.Join(base,"config.json"));if e!=nil{return e}
            if c.Scope!="production"||c.Core.InstanceName!=name{return execution.ErrIsolation}
            p,e:=pluginProfile(c,uint32(uid));if e!=nil{return e}
            var records []extension.Plugin
            if e=runPluginWorker(c.Binary,p.kind,p.dir,p.config,p.uid,p.gid,o.request,&records);e!=nil{return e}
            for _,row:=range records{
                if legacy&&row.Origin=="native"{continue}
                if legacy&&row.Status=="enabled"{row.Status="installed"}
                rows=append(rows,pluginRow{name,c.Core.AgentType,row})
            }
            return nil
        }()
        if e!=nil{failures=append(failures,fmt.Errorf("%s: %w",name,e))}
    }
    if o.json{err=json.NewEncoder(out).Encode(map[string]any{key:rows})}else if len(rows)>0{
        err=writePlugins(table,rows,o.tree,o.request.Action=="info")
    }else if len(failures)==0{_,err=fmt.Fprintln(out,"No plugins found")}
    return errors.Join(append(failures,err)...)
}

func writePlugins(table *tabwriter.Writer,rows []pluginRow,tree,info bool)error{
    fmt.Fprintln(table,"INSTANCE\tAGENT\tNAME\tTYPE\tORIGIN\tSTATUS\tSOURCE")
    for _,row:=range rows{
        fmt.Fprintf(table,"%s\t%s\t%s\t%s\t%s\t%s\t%s\n",row.Instance,row.Agent,row.Name,pluginLabel(row.Type),row.Origin,row.Status,row.Source)
        if tree||info{
            for i,child:=range row.Components{
                branch:="├──";if i==len(row.Components)-1{branch="└──"}
                fmt.Fprintf(table,"\t\t%s %s\t%s\t\t\t\n",branch,child.Name,pluginLabel(child.Type))
            }
        }
        if info&&row.Tree!=""{fmt.Fprintf(table,"\t\trevision\t\t\t\t%s\n",row.Tree)}
    }
    return table.Flush()
}
