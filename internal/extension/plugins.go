package extension

import (
    "context"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "errors"
    "fmt"
    "os"
    "path/filepath"
    "sort"
    "strings"

    "gopkg.in/yaml.v3"
)

type Component struct{
    Name string `json:"name"`
    Type string `json:"type"`
}

type Plugin struct{
    Record
    Type string `json:"type"`
    Origin string `json:"origin"`
    Status string `json:"status"`
    Components []Component `json:"components,omitempty"`
}

func ValidType(kind string)bool{
    switch kind{case "","skill","mcp","app","plugin":return true}
    return false
}

func classifyLocal(req *Request)error{
    var manifest []byte
    for _,file:=range req.Files{
        switch strings.ToLower(file.Path){
        case ".agenux-bundle.json":return ErrSkill
        case "plugin.json",".codex-plugin/plugin.json",".claude-plugin/plugin.json":
            if manifest!=nil{return errors.New("ambiguous plugin manifests")}
            manifest=file.Data
        }
    }
    if manifest==nil{
        if !namePattern.MatchString(req.Name){return errors.New("expected SKILL.md or plugin.json")}
        req.Type="skill"
        return nil
    }
    var m struct{Name,Type,URL,Package string;Skills json.RawMessage;MCPServers,Apps,Hooks json.RawMessage}
    if json.Unmarshal(manifest,&m)!=nil||!pluginID.MatchString(m.Name)||req.Name!=""{return errors.New("invalid plugin manifest")}
    req.Name=m.Name;req.Type=strings.ToLower(m.Type)
    if req.Type==""{req.Type="plugin"}
    if !ValidType(req.Type)||req.Type=="skill"{return errors.New("unsupported manifest type")}
    if m.MCPServers!=nil||m.Apps!=nil||m.Hooks!=nil{return errors.New("unsupported native plugin components")}
    if req.Type!="plugin"||m.Package!=""{
        if len(req.Files)!=1{return errors.New("expected a single configuration manifest")}
        switch req.Type{
        case "mcp":req.Source=m.URL
        case "app":req.Source=m.Name
        case "plugin":req.Source=m.Package
        }
        req.Files=nil
        return nil
    }
    if !namePattern.MatchString(m.Name){return ErrSkill}
    if m.Skills!=nil{
        var path string
        if json.Unmarshal(m.Skills,&path)!=nil||filepath.Clean(path)!="skills"{return errors.New("unsupported plugin skill layout")}
    }
    found:=map[string]bool{}
    for _,file:=range req.Files{
        parts:=strings.Split(file.Path,"/")
        if !strings.HasPrefix(file.Path,"skills/"){
            switch file.Path{case "plugin.json",".codex-plugin/plugin.json",".claude-plugin/plugin.json","LICENSE","README.md":continue}
            return fmt.Errorf("unsupported plugin file %q",file.Path)
        }
        if len(parts)<3||!namePattern.MatchString(parts[1]){return ErrSkill}
        if len(parts)==3&&parts[2]=="SKILL.md"{
            var meta struct{Name,Description string}
            if yaml.Unmarshal(file.Data,&meta)!=nil||meta.Name!=parts[1]||strings.TrimSpace(meta.Description)==""{return errors.New("invalid bundled SKILL.md")}
            found[meta.Name]=true
            req.Components=append(req.Components,Component{meta.Name,"skill"})
        }else if filepath.Base(file.Path)=="SKILL.md"{return ErrSkill}
    }
    if len(found)==0{return errors.New("plugin requires skills/<name>/SKILL.md or a supported package")}
    for _,file:=range req.Files{if strings.HasPrefix(file.Path,"skills/")&&!found[strings.Split(file.Path,"/")[1]]{return ErrSkill}}
    return nil
}

func bundleComponents(dir string)([]Component,error){
    path:=filepath.Join(dir,".agenux-bundle.json")
    if _,err:=os.Lstat(path);os.IsNotExist(err){return nil,nil}
    raw,err:=readPrivate(path,65536)
    var children []Component
    if err!=nil||json.Unmarshal(raw,&children)!=nil||len(children)==0||len(children)>256{return nil,ErrSkill}
    for _,child:=range children{
        if child.Type!="skill"||!namePattern.MatchString(child.Name){return nil,ErrSkill}
        sub,err:=checkedDir(dir,false,"skills",child.Name);if err!=nil{return nil,err}
        if _,err=readPrivate(filepath.Join(sub,"SKILL.md"),2000000);err!=nil{return nil,err}
    }
    return children,nil
}

func managedRecords(root string)([]Record,error){
    rows:=[]Record{}
    entries,err:=os.ReadDir(root);if err!=nil{return nil,err}
    for _,entry:=range entries{
        if !entry.IsDir()||!namePattern.MatchString(entry.Name()){continue}
        dir:=filepath.Join(root,entry.Name())
        if _,err=os.Lstat(filepath.Join(dir,".agenux-source.json"));os.IsNotExist(err){continue}
        row,e:=record(dir,entry.Name());if e!=nil{return nil,fmt.Errorf("%s: invalid plugin metadata",entry.Name())}
        rows=append(rows,row)
    }
    return rows,nil
}

func skillInventory(home,agent string)([]Plugin,error){
    rows:=[]Plugin{}
    for _,disabled:=range []bool{false,true}{
        root,err:=skillRoot(home,agent,false)
        status:="enabled"
        if disabled{root,err=checkedDir(home,false,".agenux-disabled");status="disabled"}
        if os.IsNotExist(err){continue};if err!=nil{return nil,err}
        records,err:=managedRecords(root);if err!=nil{return nil,err}
        for _,r:=range records{
            children,e:=bundleComponents(filepath.Join(root,r.Name));if e!=nil{return nil,e}
            kind:="skill";if len(children)>0{kind="plugin"}
            rows=append(rows,Plugin{r,kind,"managed",status,children})
        }
        if !disabled{rows=append(rows,nativeFiles(root,"skill")...)}
    }
    return rows,nil
}

func Compatible(agent string,r Request)bool{
    if r.Action!="install"{return true}
    switch r.Type{
    case "app":return agent=="codex"
    case "mcp":return agent=="codex"||strings.HasPrefix(agent,"opencode")
    case "plugin":return agent!="codex"||len(r.Components)>0||MarketplaceName(r.Source)!=""
    }
    return true
}

func Plugins(ctx context.Context,home,agent,config string,r Request,get GetJSON)([]Plugin,error){
    if !ValidType(r.Type){return nil,errors.New("expected skill, mcp, app or plugin")}
    if !Compatible(agent,r){return nil,unsupported}
    if r.Action=="install"{
        if r.Type==""{r.Type="skill"}
        bundle:=len(r.Components)>0||r.Name!=""&&MarketplaceName(r.Source)==r.Name
        if bundle&&r.Type!="plugin"{return nil,ErrSkill}
        existing,err:=Plugins(ctx,home,agent,config,Request{Action:"list",Type:r.Type},get);if err!=nil{return nil,err}
        for _,row:=range existing{
            if row.Name==r.Name&&(row.Origin!="managed"||bundle!=(len(row.Components)>0)){return nil,errors.New("plugin name already in use")}
        }
        if r.Type=="skill"||bundle{
            if _,err:=Manage(ctx,home,agent,r,get);err!=nil{return nil,err}
            return Plugins(ctx,home,agent,config,Request{Action:"info",Name:r.Name,Type:r.Type},get)
        }
        return configure(home,agent,config,r)
    }
    switch r.Action{case "list","info","remove","update","enable","disable":default:return nil,ErrSkill}
    rows,err:=skillInventory(home,agent);if err!=nil{return nil,err}
    native,err:=configured(home,agent,config);if err!=nil{return nil,err}
    rows=append(rows,native...)
    matches:=[]Plugin{}
    for _,row:=range rows{
        if r.Type!=""&&r.Type!=row.Type||r.Action!="list"&&r.Name!=row.Name{continue}
        matches=append(matches,row)
    }
    sort.SliceStable(matches,func(i,j int)bool{
        if matches[i].Name==matches[j].Name{return matches[i].Type<matches[j].Type}
        return matches[i].Name<matches[j].Name
    })
    if r.Action=="list"{return matches,nil}
    if len(matches)==0{return nil,errors.New("plugin not found")}
    if len(matches)>1{return nil,errors.New("ambiguous name, specify --type or resolve duplicate entries")}
    if r.Action=="info"{return matches,nil}
    row:=&matches[0]
    if row.Origin!="managed"{return nil,errors.New("native entry is read-only")}
    r.Type=row.Type
    if row.Type!="skill"&&len(row.Components)==0{return configure(home,agent,config,r)}
    result,err:=Manage(ctx,home,agent,r,get);if err!=nil{return nil,err}
    if r.Action=="update"{return Plugins(ctx,home,agent,config,Request{Action:"info",Name:r.Name,Type:r.Type},get)}
    row.Record=result[0]
    switch r.Action{case "enable":row.Status="enabled";case "disable":row.Status="disabled";case "remove":row.Status="removed"}
    return matches,nil
}

func MarketplaceName(link string)string{
    m:=githubLink.FindStringSubmatch(link)
    if m==nil||m[3]!=""||!sourcePattern.MatchString(m[1]+"/"+m[2]){return ""}
    return m[5]
}

func downloadBundle(ctx context.Context,stage string,r Request,get GetJSON)error{
    m:=githubLink.FindStringSubmatch(r.Source);if m==nil||m[5]!=r.Name{return ErrSkill}
    repo:=m[1]+"/"+m[2]
    dirs,err:=marketplaceDirectories(ctx,repo,r.Name,get);if err!=nil{return err}
    digest:=sha256.New()
    children:=[]Component{}
    for _,directory:=range dirs{
        name:=filepath.Base(directory)
        path:=filepath.Join(stage,"skills",name)
        if err=os.MkdirAll(filepath.Dir(path),0700);err!=nil{return err}
        if err=os.Mkdir(path,0700);err!=nil{return err}
        if _,err=download(ctx,path,name,repo,"",directory,repo,get);err!=nil{return err}
        row,e:=record(path,name);if e!=nil{return e}
        fmt.Fprintf(digest,"%s %s\n",directory,row.Tree)
        children=append(children,Component{name,"skill"})
    }
    meta,_:=json.Marshal(children)
    if err=os.WriteFile(filepath.Join(stage,".agenux-bundle.json"),meta,0600);err!=nil{return err}
    raw,_:=json.Marshal(Record{Skill{r.Name,r.Source},hex.EncodeToString(digest.Sum(nil))})
    return os.WriteFile(filepath.Join(stage,".agenux-source.json"),raw,0600)
}
