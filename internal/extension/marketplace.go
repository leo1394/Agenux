package extension

import (
    "context"
    "encoding/base64"
    "encoding/json"
    "fmt"
    "net/url"
    "path"
    "regexp"
    "strings"
)

var githubLink=regexp.MustCompile(`^https://github\.com/([^/#]+)/([^/#]+)(?:/tree/([^/#]+)/([^#]+))?/?(?:#([a-z0-9-]+))?$`)

var treePart=regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]*$`)

func SkillTree(link string)(name,repo,ref,dir string){
    m:=githubLink.FindStringSubmatch(link)
    if m==nil||len(link)>512||m[5]!=""||!treePart.MatchString(m[3])||!sourcePattern.MatchString(m[1]+"/"+m[2]){return}
    d:=strings.TrimSuffix(m[4],"/")
    for _,part:=range strings.Split(d,"/"){if !treePart.MatchString(part){return}}
    if !namePattern.MatchString(path.Base(d)){return}
    return path.Base(d),m[1]+"/"+m[2],m[3],d
}

func skillTreeName(link string)string{name,_,_,_:=SkillTree(link);return name}

type catalogPlugin struct {
    Name string
    Description string
    Source json.RawMessage
    Skills []string
}

func marketplace(ctx context.Context,repo string,get GetJSON)([]catalogPlugin,error){
    if !sourcePattern.MatchString(repo){return nil,ErrSkill}
    var file struct{Content,Encoding string}
    if err:=get(ctx,"https://api.github.com/repos/"+repo+"/contents/.claude-plugin/marketplace.json",&file);err!=nil{return nil,err}
    data,err:=base64.StdEncoding.DecodeString(file.Content)
    var doc struct{Plugins []catalogPlugin}
    if err!=nil || file.Encoding!="base64" || json.Unmarshal(data,&doc)!=nil || doc.Plugins==nil{return nil,fmt.Errorf("invalid marketplace: %s",repo)}
    return doc.Plugins,nil
}

func SearchMarketplace(ctx context.Context,source,query string,get GetJSON)([]string,error){
    repo:=strings.TrimSuffix(strings.TrimPrefix(source,"https://github.com/"),"/")
    plugins,err:=marketplace(ctx,repo,get)
    if err!=nil{return nil,err}
    var links []string
    for _,p:=range plugins{
        if namePattern.MatchString(p.Name) && strings.Contains(strings.ToLower(p.Name+" "+p.Description),strings.ToLower(query)){
            links=append(links,"https://github.com/"+repo+"#"+p.Name)
        }
    }
    return links,nil
}

func InstallLink(ctx context.Context,home,link string,plugin bool,get GetJSON)([]string,error){
    m:=githubLink.FindStringSubmatch(link)
    if m==nil{return nil,fmt.Errorf("invalid GitHub link: %s",link)}
    repo:=m[1]+"/"+m[2]
    if !sourcePattern.MatchString(repo){return nil,ErrSkill}
    if !plugin{
        name:=m[5]
        directory:=strings.TrimSuffix(m[4],"/")
        if directory!=""{if path.Clean(directory)!=directory||strings.HasPrefix(directory,"..")||name!=""{return nil,ErrSkill};name=path.Base(directory)}
        if name==""{return nil,fmt.Errorf("select a skill with #name or /tree/REF/path")}
        _,err:=installSkill(ctx,home,name,repo,m[3],directory,link,get)
        return []string{path.Join(home,"installed-skills",name)},err
    }
    if m[5]==""||m[3]!=""{return nil,fmt.Errorf("select a marketplace plugin with #name")}
    dirs,err:=marketplaceDirectories(ctx,repo,m[5],get);if err!=nil{return nil,err}
    var installed []string
    for _,directory:=range dirs{
        name:=path.Base(directory)
        _,err:=installSkill(ctx,home,name,repo,"",directory,link+"/"+url.PathEscape(directory),get)
        if err!=nil{return nil,err}
        installed=append(installed,path.Join(home,"installed-skills",name))
    }
    return installed,nil
}

func marketplaceDirectories(ctx context.Context,repo,plugin string,get GetJSON)([]string,error){
    catalog,err:=marketplace(ctx,repo,get)
    if err!=nil{return nil,err}
    for _,p:=range catalog{
        if p.Name!=plugin{continue}
        var root string
        if json.Unmarshal(p.Source,&root)!=nil||!strings.HasPrefix(root,"./"){return nil,fmt.Errorf("plugin %s requires a repository-relative source",p.Name)}
        root=path.Clean(root)
        dirs:=p.Skills
        if len(dirs)==0{
            var entries []struct{Name,Type string}
            address:="https://api.github.com/repos/"+repo+"/contents/"+path.Join(root,"skills")
            if err=get(ctx,address,&entries);err!=nil{return nil,fmt.Errorf("read plugin skills: %w",err)}
            for _,entry:=range entries{if entry.Type=="dir"{dirs=append(dirs,path.Join("skills",entry.Name))}}
        }
        var installed []string
        for _,d:=range dirs{
            directory:=path.Join(root,d)
            if strings.HasPrefix(directory,"..")||strings.ContainsAny(directory,"?#%")||path.IsAbs(d){return nil,ErrSkill}
            if !namePattern.MatchString(path.Base(directory))||len(installed)>=64{return nil,ErrSkill}
            installed=append(installed,directory)
        }
        if len(installed)==0{return nil,fmt.Errorf("plugin %s has no installable skills",p.Name)}
        return installed,nil
    }
    return nil,fmt.Errorf("plugin %s missing from %s",plugin,repo)
}
