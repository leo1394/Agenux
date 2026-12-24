package extension

import (
    "bytes"
    "encoding/json"
    "errors"
    "fmt"
    "net/url"
    "os"
    "path/filepath"
    "reflect"
    "regexp"
    "sort"
    "strings"

    "github.com/pelletier/go-toml/v2"
    "github.com/tidwall/jsonc"
)

var pluginID=regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
var nativeID=regexp.MustCompile(`^@?[a-zA-Z0-9][a-zA-Z0-9._/@+-]{0,179}$`)
var packageID=regexp.MustCompile(`^(@[a-z0-9.-]+/)?[a-z0-9][a-z0-9._-]*@[0-9]+\.[0-9]+\.[0-9]+(-[a-z0-9.-]+)?$`)
var unsupported=errors.New("unsupported plugin type for this agent")
var changed=errors.New("native configuration changed, refusing to overwrite it")

type setting struct{
    Name,Type,Value string
    Enabled bool
}
type pluginConfig struct{
    agent,dir,path,key string
    raw,metadata []byte
    doc map[string]any
    managed map[string]setting
    readOnly bool
}

func nativePlugin(name,kind,status string)Plugin{
    return Plugin{Record:Record{Skill:Skill{name,"native"}},Type:kind,Origin:"native",Status:status}
}

func nativeFiles(root,kind string)[]Plugin{
    rows:=[]Plugin{}
    entries,_:=os.ReadDir(root)
    for _,entry:=range entries{
        name:=entry.Name()
        if !pluginID.MatchString(name)||entry.Type()&os.ModeSymlink!=0{continue}
        if kind=="skill"{
            if !entry.IsDir(){continue}
            dir:=filepath.Join(root,name)
            if _,err:=os.Lstat(filepath.Join(dir,".agenux-source.json"));!os.IsNotExist(err){continue}
            st,err:=os.Lstat(filepath.Join(dir,"SKILL.md"));if err!=nil||!st.Mode().IsRegular(){continue}
        }else if entry.IsDir(){
            if _,err:=os.Lstat(filepath.Join(root,name,"index.ts"));err!=nil{continue}
        }else{
            ext:=filepath.Ext(name);if ext!=".js"&&ext!=".ts"&&ext!=".mjs"{continue}
            name=strings.TrimSuffix(name,ext)
        }
        rows=append(rows,nativePlugin(name,kind,"discovered"))
    }
    return rows
}

func optionalFile(path string)([]byte,error){
    if _,err:=os.Lstat(path);os.IsNotExist(err){return nil,nil}
    return readPrivate(path,2000000)
}

func loadConfig(home,agent,config string,create bool)(pluginConfig,error){
    c:=pluginConfig{agent:agent,doc:map[string]any{},managed:map[string]setting{}}
    var err error
    file:="opencode.json";c.key="plugin"
    switch agent{
    case "opencode":c.dir,err=checkedDir(home,create,".config","opencode")
    case "opencode-xdg":c.dir,err=checkedDir(home,create,"opencode")
    case "codex","pi":
        if agent=="pi"{file="settings.json";c.key="packages"}else{file="config.toml"}
        if config!=""{c.dir,err=checkedDir(config,false)}else if agent=="pi"{c.dir,err=checkedDir(home,create,".pi","agent")}else{c.dir,err=checkedDir(home,create,".codex")}
    default:return c,unsupported
    }
    if os.IsNotExist(err)&&!create{return c,nil}
    if err!=nil{return c,err}
    c.path=filepath.Join(c.dir,file)
    c.raw,err=optionalFile(c.path);if err!=nil{return c,err}
    if strings.HasPrefix(agent,"opencode"){
        extra,e:=optionalFile(c.path+"c");if e!=nil{return c,e}
        if extra!=nil{
            c.readOnly=true
            if c.raw!=nil{return c,errors.New("both opencode.json and opencode.jsonc exist, cannot resolve plugin ownership")}
            c.raw=extra
        }
    }
    if c.raw!=nil{
        if agent=="codex"{err=toml.Unmarshal(c.raw,&c.doc)}else{
            raw:=jsonc.ToJSON(c.raw)
            if !json.Valid(c.raw){c.readOnly=true}
            decoder:=json.NewDecoder(bytes.NewReader(raw));decoder.UseNumber()
            if !json.Valid(raw)||decoder.Decode(&c.doc)!=nil||c.doc==nil{return c,errors.New("invalid agent configuration")}
        }
        if err!=nil{return c,errors.New("invalid agent configuration")}
    }
    c.metadata,err=optionalFile(filepath.Join(c.dir,".agenux-plugins.json"));if err!=nil{return c,err}
    if c.metadata!=nil&&(json.Unmarshal(c.metadata,&c.managed)!=nil||c.managed==nil){return c,ErrSkill}
    for key,s:=range c.managed{if key!=s.Type+":"+s.Name||s.validate(agent)!=nil{return c,ErrSkill}}
    return c,nil
}

func(s setting)validate(agent string)error{
    if !pluginID.MatchString(s.Name){return errors.New("invalid plugin name")}
    switch s.Type{
    case "mcp":
        if agent=="pi"{return unsupported}
        u,err:=url.Parse(s.Value)
        if err!=nil||len(s.Value)>2048||u.Scheme!="https"||u.Hostname()==""||u.User!=nil||u.RawQuery!=""||u.Fragment!=""{return errors.New("expected HTTPS MCP URL without credentials, query or fragment")}
    case "app":
        if agent!="codex"{return unsupported}
        if s.Name!=s.Value{return errors.New("expected Codex app ID")}
    case "plugin":
        if agent=="codex"{return unsupported}
        if !packageID.MatchString(s.Value)||len(s.Value)>180{return errors.New("expected a pinned npm package such as example@1.2.3")}
    default:return unsupported
    }
    return nil
}

func(s setting)packageName(agent string)string{
    if agent=="pi"{return "npm:"+s.Value}
    return s.Value
}

func(s setting)entry(agent string)(string,map[string]any){
    values:=map[string]any{"enabled":s.Enabled}
    if s.Type=="app"{return "apps",values}
    values["url"]=s.Value
    if agent=="codex"{return "mcp_servers",values}
    values["type"]="remote"
    return "mcp",values
}

func(s setting)block()string{
    key,_:=s.entry("codex")
    block:=fmt.Sprintf("\n[%s.%q]\nenabled = %t\n",key,s.Name,s.Enabled)
    if s.Type=="mcp"{block+=fmt.Sprintf("url = %q\n",s.Value)}
    return block
}

func(c pluginConfig)inventory()([]Plugin,error){
    index:=map[string]Plugin{}
    sections:=map[string]string{"mcp":"mcp"}
    if c.agent=="codex"{sections=map[string]string{"mcp_servers":"mcp","apps":"app","plugins":"plugin"}}
    for key,kind:=range sections{
        group,_:=c.doc[key].(map[string]any)
        for name,v:=range group{
            if !nativeID.MatchString(name){continue}
            vals,_:=v.(map[string]any)
            status:="configured";if vals["enabled"]==false{status="disabled"}
            row:=nativePlugin(name,kind,status)
            if kind=="plugin"&&c.agent=="codex"{row.Components=codexComponents(c.dir,name)}
            index[kind+":"+name]=row
        }
    }
    if c.agent!="codex"{
        packages,_:=c.doc[c.key].([]any)
        for _,v:=range packages{
            if tuple,ok:=v.([]any);ok&&len(tuple)>0{v=tuple[0]}
            if obj,ok:=v.(map[string]any);ok{v=obj["source"]}
            name,_:=v.(string);name=strings.TrimPrefix(name,"npm:")
            if nativeID.MatchString(name){index["plugin:"+name]=nativePlugin(name,"plugin","configured")}
        }
    }
    keys:=make([]string,0,len(c.managed))
    for key:=range c.managed{keys=append(keys,key)}
    sort.Strings(keys)
    for _,key:=range keys{
        s:=c.managed[key]
        if s.Type=="plugin"&&s.Enabled{delete(index,"plugin:"+s.Value)}
        status:="enabled";if !s.Enabled{status="disabled"}
        if !c.matches(s){status="modified"}
        index[key]=Plugin{Record:Record{Skill:Skill{s.Name,"local"}},Type:s.Type,Origin:"managed",Status:status}
    }
    rows:=[]Plugin{}
    for _,row:=range index{rows=append(rows,row)}
    if c.dir!=""{
        sub:="plugins";if c.agent=="pi"{sub="extensions"}
        if c.agent!="codex"{if dir,e:=checkedDir(c.dir,false,sub);e==nil{rows=append(rows,nativeFiles(dir,"plugin")...)}}
        if c.agent=="pi"||c.agent=="codex"{if dir,e:=checkedDir(c.dir,false,"skills");e==nil{rows=append(rows,nativeFiles(dir,"skill")...)}}
    }
    return rows,nil
}

func configured(home,agent,config string)([]Plugin,error){
    c,err:=loadConfig(home,agent,config,false);if err!=nil{return nil,err}
    return c.inventory()
}

func(c pluginConfig)matches(s setting)bool{
    if s.Type=="plugin"{
        packages,_:=c.doc[c.key].([]any);count:=0
        for _,v:=range packages{if v==s.packageName(c.agent){count++}}
        return s.Enabled&&count==1||!s.Enabled&&count==0
    }
    key,entry:=s.entry(c.agent)
    group,_:=c.doc[key].(map[string]any)
    return reflect.DeepEqual(group[s.Name],entry)
}

func(c pluginConfig)edit(old,next *setting)([]byte,error){
    if c.readOnly{return nil,errors.New("JSONC configuration is read-only")}
    raw:=c.raw
    if old!=nil&&!c.matches(*old){return nil,changed}
    if old!=nil&&old.Type=="plugin"||next!=nil&&next.Type=="plugin"{
        packages,ok:=c.doc[c.key].([]any)
        if !ok&&c.doc[c.key]!=nil{return nil,changed}
        result:=[]any{}
        for _,v:=range packages{
            if old!=nil&&old.Enabled&&v==old.packageName(c.agent){continue}
            if next!=nil&&v==next.packageName(c.agent){return nil,changed}
            result=append(result,v)
        }
        if next!=nil&&next.Enabled{result=append(result,next.packageName(c.agent))}
        c.doc[c.key]=result
    }else{
        if old!=nil{
            key,_:=old.entry(c.agent)
            group,_:=c.doc[key].(map[string]any);delete(group,old.Name)
            if c.agent=="codex"{
                block:=[]byte(old.block());if bytes.Count(raw,block)!=1{return nil,changed}
                raw=bytes.Replace(raw,block,nil,1)
            }
        }
        if next!=nil{
            key,entry:=next.entry(c.agent)
            group,ok:=c.doc[key].(map[string]any)
            if !ok&&c.doc[key]!=nil{return nil,changed}
            if !ok{group=map[string]any{};c.doc[key]=group}
            if _,exists:=group[next.Name];exists{return nil,changed}
            group[next.Name]=entry
            if c.agent=="codex"{raw=append(bytes.Clone(raw),next.block()...)}
        }
    }
    if c.agent=="codex"{
        var verify map[string]any
        if toml.Unmarshal(raw,&verify)!=nil{return nil,changed}
        if old!=nil{key,_:=old.entry(c.agent);if g,_:=c.doc[key].(map[string]any);len(g)==0&&verify[key]==nil{delete(c.doc,key)}}
        if !reflect.DeepEqual(verify,c.doc)&&!(len(verify)==0&&len(c.doc)==0){return nil,changed}
        return raw,nil
    }
    return json.MarshalIndent(c.doc,"","  ")
}

func replaceConfig(path string,previous,data []byte)error{
    f,err:=os.CreateTemp(filepath.Dir(path),".agenux-config-");if err!=nil{return err}
    defer os.Remove(f.Name())
    _,err=f.Write(data);closeErr:=f.Close();if err!=nil{return err};if closeErr!=nil{return closeErr}
    actual,err:=optionalFile(path);if err!=nil||!bytes.Equal(actual,previous)||(actual==nil)!=(previous==nil){return changed}
    if data==nil{return os.Remove(path)}
    return os.Rename(f.Name(),path)
}

func configure(home,agent,config string,r Request)([]Plugin,error){
    if r.Action=="install"{if err:=(setting{r.Name,r.Type,r.Source,true}).validate(agent);err!=nil{return nil,err}}
    c,err:=loadConfig(home,agent,config,true);if err!=nil{return nil,err}
    lock:=filepath.Join(c.dir,".agenux-plugins.lock")
    if err=os.Mkdir(lock,0700);err!=nil{return nil,err};defer os.Remove(lock)
    key:=r.Type+":"+r.Name
    s,exists:=c.managed[key]
    var old,next *setting
    if exists{copy:=s;old=&copy}else if r.Action!="install"{return nil,changed}
    switch r.Action{
    case "install":
        s=setting{r.Name,r.Type,r.Source,!exists||s.Enabled}
        if err=s.validate(agent);err!=nil{return nil,err}
    case "disable":s.Enabled=false
    case "enable":s.Enabled=true
    case "remove":
    case "update":return nil,errors.New("reinstall the manifest or pinned package to update it")
    default:return nil,ErrSkill
    }
    status:="removed"
    if r.Action=="remove"{delete(c.managed,key)}else{
        status="enabled";if !s.Enabled{status="disabled"}
        next=&s;c.managed[key]=s
    }
    data,err:=c.edit(old,next);if err!=nil{return nil,err}
    meta,err:=json.Marshal(c.managed);if err!=nil{return nil,err}
    if err=replaceConfig(c.path,c.raw,data);err!=nil{return nil,err}
    if err=replaceConfig(filepath.Join(c.dir,".agenux-plugins.json"),c.metadata,meta);err!=nil{
        return nil,errors.Join(err,replaceConfig(c.path,data,c.raw))
    }
    return []Plugin{{Record:Record{Skill:Skill{r.Name,"local"}},Type:r.Type,Origin:"managed",Status:status}},nil
}

// Only describe a cached release when its version can be resolved unambiguously.
func codexComponents(config,id string)[]Component{
    name,market,ok:=strings.Cut(id,"@")
    if !ok||!pluginID.MatchString(name)||!pluginID.MatchString(market){return nil}
    base,err:=checkedDir(config,false,"plugins","cache",market,name);if err!=nil{return nil}
    versions,err:=os.ReadDir(base);if err!=nil{return nil}
    dir:=""
    for _,v:=range versions{
        if !v.IsDir()||!pluginID.MatchString(v.Name()){continue}
        if dir!=""{return nil}
        dir,err=checkedDir(base,false,v.Name());if err!=nil{return nil}
    }
    if dir==""{return nil}
    children:=[]Component{}
    if root,e:=checkedDir(dir,false,"skills");e==nil{
        for _,row:=range nativeFiles(root,"skill"){children=append(children,Component{row.Name,row.Type})}
    }
    for _,part:=range []struct{file,key,kind string}{{".app.json","apps","app"},{".mcp.json","mcpServers","mcp"}}{
        data,e:=optionalFile(filepath.Join(dir,part.file));if e!=nil||data==nil{continue}
        var doc map[string]map[string]json.RawMessage
        if json.Unmarshal(data,&doc)!=nil{continue}
        for key:=range doc[part.key]{if pluginID.MatchString(key){children=append(children,Component{key,part.kind})}}
    }
    sort.Slice(children,func(i,j int)bool{
        if children[i].Type!=children[j].Type{return children[i].Type<children[j].Type}
        return children[i].Name<children[j].Name
    })
    return children
}
