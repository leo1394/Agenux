// Package extension implements bounded native extensions under an execution UID.
package extension

import (
    "context"
    "crypto/sha1"
    "encoding/base64"
    "encoding/hex"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net/http"
    "net/url"
    "os"
    "path/filepath"
    "regexp"
    "sort"
    "strings"
    "syscall"
    "time"
    "unicode/utf8"
)
var ErrSkill=errors.New("SKILL_OPERATION_FAILED")
var namePattern=regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
var sourcePattern=regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)
var shaPattern=regexp.MustCompile(`^[a-f0-9]{40}$`)
type Skill struct{Name string `json:"name"`;Source string `json:"source"`}
type GetJSON func(context.Context,string,any)error
func Fetch(ctx context.Context,address string,target any)error{
    parsed,e:=url.Parse(address);if e!=nil||parsed.Scheme!="https"||parsed.User!=nil||parsed.Port()!=""||(parsed.Host!="skills.sh"&&parsed.Host!="api.github.com"){return ErrSkill}
    client:=http.Client{Timeout:20*time.Second,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
    request,e:=http.NewRequestWithContext(ctx,"GET",address,nil);if e!=nil{return ErrSkill};request.Header.Set("Accept","application/json")
    response,e:=client.Do(request);if e!=nil{return ErrSkill};defer response.Body.Close();if response.StatusCode!=200{return ErrSkill}
    raw,e:=io.ReadAll(io.LimitReader(response.Body,4000001));if e!=nil||len(raw)>4000000||!utf8.Valid(raw)||json.Unmarshal(raw,target)!=nil{return ErrSkill};return nil
}
func Search(ctx context.Context,query string,get GetJSON)([]Skill,error){
    query=strings.TrimSpace(query)
    if strings.Contains(query,"://"){
        name,repo,ref,dir:=SkillTree(query);if name==""{return nil,ErrSkill}
        var item struct{Type,Path string}
        if get(ctx,"https://api.github.com/repos/"+repo+"/contents/"+dir+"/SKILL.md?ref="+url.QueryEscape(ref),&item)!=nil||item.Type!="file"||item.Path!=dir+"/SKILL.md"{return nil,ErrSkill}
        return []Skill{{name,query}},nil
    }
    if query==""||len(query)>512||len([]rune(query))>128{return nil,ErrSkill};for _,c:=range query{if c<32||c==127{return nil,ErrSkill}}
    var reply struct{Skills []struct{SkillID,Source string}};if get(ctx,"https://skills.sh/api/search?q="+url.QueryEscape(strings.Join(strings.Fields(query),"-"))+"&limit=20",&reply)!=nil{return nil,ErrSkill}
    skills:=[]Skill{};seen:=map[string]bool{};for i,row:=range reply.Skills{if i>=100||len(skills)>=20{break};key:=row.Source+"@"+row.SkillID;if namePattern.MatchString(row.SkillID)&&sourcePattern.MatchString(row.Source)&&!seen[key]{skills=append(skills,Skill{row.SkillID,row.Source});seen[key]=true}};return skills,nil
}
func privateDirectory(path string)error{st,e:=os.Lstat(path);if e!=nil||!st.IsDir()||st.Mode().Perm()!=0700{return ErrSkill};owner,ok:=st.Sys().(*syscall.Stat_t);if !ok||owner.Uid!=uint32(os.Geteuid()){return ErrSkill};return nil}
func readPrivate(path string,limit int64)([]byte,error){fd,e:=syscall.Open(path,syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0);if e!=nil{return nil,ErrSkill};f:=os.NewFile(uintptr(fd),"skill");defer f.Close();st,e:=f.Stat();if e!=nil||!st.Mode().IsRegular()||st.Mode().Perm()&0022!=0||st.Sys().(*syscall.Stat_t).Uid!=uint32(os.Geteuid())||st.Sys().(*syscall.Stat_t).Nlink!=1||st.Size()>limit{return nil,ErrSkill};raw,e:=io.ReadAll(io.LimitReader(f,limit+1));if e!=nil||int64(len(raw))>limit{return nil,ErrSkill};return raw,nil}
func Installed(home string)([]string,error){
    if privateDirectory(home)!=nil{return nil,ErrSkill};root:=filepath.Join(home,"installed-skills");if _,e:=os.Lstat(root);os.IsNotExist(e){return []string{},nil};if privateDirectory(root)!=nil{return nil,ErrSkill};entries,e:=os.ReadDir(root);if e!=nil||len(entries)>512{return nil,ErrSkill};result:=[]string{}
    for _,entry:=range entries{if !namePattern.MatchString(entry.Name()){continue};dir:=filepath.Join(root,entry.Name());if privateDirectory(dir)!=nil{return nil,ErrSkill};children,e:=bundleComponents(dir);if e!=nil{return nil,e}
        if len(children)>0{for _,child:=range children{result=append(result,filepath.Join(dir,"skills",child.Name))};continue}
        if _,e:=readPrivate(filepath.Join(dir,"SKILL.md"),2000000);e!=nil{return nil,e};result=append(result,dir)};sort.Strings(result);return result,nil
}
func Install(ctx context.Context,home,name,source string,get GetJSON)(Skill,error){
    return installSkill(ctx,home,name,source,"","",source,get)
}
func installSkill(ctx context.Context,home,name,source,ref,directory,identity string,get GetJSON)(Skill,error){
    result:=Skill{name,identity};if !namePattern.MatchString(name)||!sourcePattern.MatchString(source)||privateDirectory(home)!=nil{return result,ErrSkill}
    root:=filepath.Join(home,"installed-skills");if e:=os.Mkdir(root,0700);e!=nil&&!os.IsExist(e){return result,ErrSkill};if privateDirectory(root)!=nil{return result,ErrSkill}
    lock:=filepath.Join(root,".lock-"+name);if os.Mkdir(lock,0700)!=nil{return result,ErrSkill};defer os.Remove(lock)
    target:=filepath.Join(root,name);if _,e:=os.Lstat(target);e==nil{if privateDirectory(target)!=nil{return result,ErrSkill};raw,e:=readPrivate(filepath.Join(target,".agenux-source.json"),4096);var saved Skill;if e!=nil||json.Unmarshal(raw,&saved)!=nil||saved!=result{return result,ErrSkill};_,e=readPrivate(filepath.Join(target,"SKILL.md"),2000000);return result,e}else if !os.IsNotExist(e){return result,ErrSkill}
    stage,e:=os.MkdirTemp(home,".stage-");if e!=nil{return result,e};defer os.RemoveAll(stage)
    if _,e=download(ctx,stage,name,source,ref,directory,identity,get);e!=nil{return result,e}
    return result,os.Rename(stage,target)
}
func download(ctx context.Context,stage,name,source,ref,directory,identity string,get GetJSON)(Skill,error){
    result:=Skill{name,identity}
    if !sourcePattern.MatchString(source)||!namePattern.MatchString(name){return result,ErrSkill}
    var repository struct{DefaultBranch string `json:"default_branch"`};base:="https://api.github.com/repos/"+source
    if ref==""{if get(ctx,base,&repository)!=nil||repository.DefaultBranch==""||len(repository.DefaultBranch)>256{return result,ErrSkill};ref=repository.DefaultBranch}
    type item struct{Path,Type,Mode,SHA string;Size int};var tree struct{SHA string;Truncated bool;Tree []item}
    if get(ctx,base+"/git/trees/"+url.PathEscape(ref)+"?recursive=1",&tree)!=nil||tree.Truncated||!shaPattern.MatchString(tree.SHA)||len(tree.Tree)>50000{return result,ErrSkill}
    prefix:="";matches:=0;for _,file:=range tree.Tree{if file.Type=="blob"&&file.Mode=="100644"&&((directory!="" && file.Path==filepath.Join(directory,"SKILL.md")) || (directory=="" && (file.Path==name+"/SKILL.md"||strings.HasSuffix(file.Path,"/"+name+"/SKILL.md")))){matches++;prefix=strings.TrimSuffix(file.Path,"SKILL.md")}};if matches!=1{return result,ErrSkill}
    total,count:=0,0
    for _,file:=range tree.Tree{if !strings.HasPrefix(file.Path,prefix)||file.Type=="tree"{continue};count++;relative:=strings.TrimPrefix(file.Path,prefix)
        if count>256||file.Type!="blob"||(file.Mode!="100644"&&file.Mode!="100755")||!shaPattern.MatchString(file.SHA)||file.Size<0||file.Size>2000000||strings.EqualFold(relative,".agenux-source.json")||strings.EqualFold(relative,".agenux-bundle.json")||strings.ContainsAny(relative,"\\\x00\r\n")||!utf8.ValidString(relative){return result,ErrSkill};for _,c:=range relative{if c<32||c==127{return result,ErrSkill}};for _,part:=range strings.Split(relative,"/"){if part==""||part=="."||part==".."{return result,ErrSkill}}
        var blob struct{Encoding,Content string};if get(ctx,base+"/git/blobs/"+file.SHA,&blob)!=nil||blob.Encoding!="base64"{return result,ErrSkill};data,e:=base64.StdEncoding.DecodeString(strings.ReplaceAll(strings.ReplaceAll(blob.Content,"\n",""),"\r",""));total+=len(data);if e!=nil||len(data)!=file.Size||total>8000000{return result,ErrSkill}
        hash:=sha1.New();fmt.Fprintf(hash,"blob %d%c",len(data),0);hash.Write(data);if hex.EncodeToString(hash.Sum(nil))!=file.SHA{return result,ErrSkill}
        path:=filepath.Join(stage,relative);if os.MkdirAll(filepath.Dir(path),0700)!=nil{return result,ErrSkill};mode:=os.FileMode(0600);if file.Mode=="100755"{mode=0700};f,e:=os.OpenFile(path,os.O_CREATE|os.O_EXCL|os.O_WRONLY,mode);if e!=nil{return result,ErrSkill};_,e=f.Write(data);closeErr:=f.Close();if e!=nil||closeErr!=nil{return result,ErrSkill}
    }
    raw,e:=readPrivate(filepath.Join(stage,"SKILL.md"),2000000);if e!=nil||!utf8.Valid(raw){return result,ErrSkill};lines:=strings.Split(strings.ReplaceAll(string(raw),"\r\n","\n"),"\n");if len(lines)<3||lines[0]!="---"{return result,ErrSkill};valid,closed:=false,false;for _,line:=range lines[1:]{if line=="---"{closed=true;break};if line=="name: "+name||line=="name: \""+name+"\""||line=="name: '"+name+"'"{valid=true}};if !valid||!closed{return result,ErrSkill}
    metadata,_:=json.Marshal(map[string]string{"name":name,"source":identity,"tree":tree.SHA});if os.WriteFile(filepath.Join(stage,".agenux-source.json"),metadata,0600)!=nil{return result,ErrSkill};return result,nil
}
