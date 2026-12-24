package extension

import (
    "context"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "path/filepath"
    "strings"
    "syscall"
    "unicode/utf8"

    "gopkg.in/yaml.v3"
)

type Record struct{
    Skill
    Tree string `json:"tree"`
}
type File struct{Path string;Data []byte;Executable bool}
type Request struct{Action,Name,Source,Type string;Files []File;Components []Component}

func Local(dir string)(Request,error){
    req:=Request{Action:"install",Source:"local"}
    total:=0
    err:=filepath.WalkDir(dir,func(path string,d os.DirEntry,err error)error{
        if err!=nil{return err}
        if d.IsDir(){if d.Name()==".git"{return filepath.SkipDir};return nil}
        rel,err:=filepath.Rel(dir,path)
        if err!=nil||strings.EqualFold(rel,".agenux-source.json")||!d.Type().IsRegular()||len(req.Files)>=256||!utf8.ValidString(rel)||len(rel)>1024{return ErrSkill}
        fd,err:=syscall.Open(path,syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0);if err!=nil{return err}
        f:=os.NewFile(uintptr(fd),path);defer f.Close()
        st,err:=f.Stat();if err!=nil||!st.Mode().IsRegular()||st.Sys().(*syscall.Stat_t).Nlink!=1{return ErrSkill}
        data,err:=io.ReadAll(io.LimitReader(f,2000001));total+=len(data)
        if err!=nil||len(data)>2000000||total>8000000{return ErrSkill}
        if rel=="SKILL.md"{
            lines:=strings.Split(strings.ReplaceAll(string(data),"\r\n","\n"),"\n")
            var meta struct{Name,Description string}
            if len(lines)<3||lines[0]!="---"||!utf8.Valid(data){return ErrSkill}
            for i:=1;i<len(lines);i++{if lines[i]=="---"{
                if yaml.Unmarshal([]byte(strings.Join(lines[1:i],"\n")),&meta)!=nil||strings.TrimSpace(meta.Description)==""{return ErrSkill}
                req.Name=meta.Name;break
            }}
        }
        req.Files=append(req.Files,File{rel,data,st.Mode()&0111!=0})
        return nil
    })
    if err!=nil{return req,err}
    if err=classifyLocal(&req);err!=nil{return req,err}
    return req,nil
}

func writeLocal(stage string,r Request)error{
    hash:=sha256.New()
    for _,file:=range r.Files{
        if !filepath.IsLocal(file.Path)||filepath.Clean(file.Path)!=file.Path||file.Path==".agenux-source.json"||strings.ContainsAny(file.Path,"\\\x00\r\n"){return ErrSkill}
        target:=filepath.Join(stage,file.Path)
        if err:=os.MkdirAll(filepath.Dir(target),0700);err!=nil{return err}
        mode:=os.FileMode(0600);if file.Executable{mode=0700}
        f,err:=os.OpenFile(target,os.O_CREATE|os.O_EXCL|os.O_WRONLY,mode);if err!=nil{return err}
        _,err=f.Write(file.Data);closeErr:=f.Close();if err!=nil||closeErr!=nil{return ErrSkill}
        fmt.Fprintf(hash,"%q %o %x\n",file.Path,mode,sha256.Sum256(file.Data))
    }
    if len(r.Components)>0{
        meta,_:=json.Marshal(r.Components)
        if err:=os.WriteFile(filepath.Join(stage,".agenux-bundle.json"),meta,0600);err!=nil{return err}
    }
    raw,_:=json.Marshal(Record{Skill{r.Name,r.Source},hex.EncodeToString(hash.Sum(nil))})
    return os.WriteFile(filepath.Join(stage,".agenux-source.json"),raw,0600)
}

func skillRoot(home,agent string,create bool)(string,error){
    parts:=map[string][]string{"pi":{"installed-skills"},"opencode":{".config","opencode","skills"},"opencode-xdg":{"opencode","skills"},"codex":{".agents","skills"}}[agent]
    if len(parts)==0{return "",ErrSkill}
    return checkedDir(home,create,parts...)
}

func checkedDir(home string,create bool,parts ...string)(string,error){
    if !filepath.IsAbs(home){return "",ErrSkill}
    path:=home
    for i:=0;i<=len(parts);i++{
        if i>0{
            path=filepath.Join(path,parts[i-1])
            if create{if err:=os.Mkdir(path,0700);err!=nil&&!os.IsExist(err){return "",err}}
        }
        st,err:=os.Lstat(path);if err!=nil{return "",err}
        if !st.IsDir()||st.Mode().Perm()&0022!=0||st.Sys().(*syscall.Stat_t).Uid!=uint32(os.Geteuid()){return "",ErrSkill}
    }
    return path,nil
}

func record(dir,name string)(Record,error){
    var row Record
    if privateDirectory(dir)!=nil{return row,ErrSkill}
    raw,err:=readPrivate(filepath.Join(dir,".agenux-source.json"),4096)
    if err!=nil||json.Unmarshal(raw,&row)!=nil||row.Name!=name||!namePattern.MatchString(name)||row.Source!="local"&&!sourcePattern.MatchString(row.Source)&&MarketplaceName(row.Source)!=name&&skillTreeName(row.Source)!=name{return row,ErrSkill}
    if _,err=hex.DecodeString(row.Tree);err!=nil||len(row.Tree)!=40&&len(row.Tree)!=64{return row,ErrSkill}
    children,err:=bundleComponents(dir)
    if err==nil&&len(children)==0{_,err=readPrivate(filepath.Join(dir,"SKILL.md"),2000000)}
    return row,err
}

func Manage(ctx context.Context,home,agent string,r Request,get GetJSON)([]Record,error){
    rows:=[]Record{}
    if r.Action!="list"&&!namePattern.MatchString(r.Name){return nil,errors.New("invalid skill name")}
    if r.Action=="install"&&r.Source!="local"&&!sourcePattern.MatchString(r.Source)&&skillTreeName(r.Source)!=r.Name&&!(r.Type=="plugin"&&MarketplaceName(r.Source)==r.Name){return nil,errors.New("expected GitHub OWNER/REPO")}
    if r.Action=="install"&&r.Source=="local"&&len(r.Files)==0{return nil,ErrSkill}
    root,err:=skillRoot(home,agent,r.Action=="install")
    if r.Action=="list"&&os.IsNotExist(err){return rows,nil}
    if err!=nil{return nil,err}
    if r.Action=="list"{
        return managedRecords(root)
    }
    lock:=filepath.Join(root,".lock-"+r.Name)
    if err=os.Mkdir(lock,0700);err!=nil{return nil,err};defer os.Remove(lock)
    target:=filepath.Join(root,r.Name)
    disabledDir,e:=checkedDir(home,false,".agenux-disabled")
    disabled:=false
    if e==nil{
        alternate:=filepath.Join(disabledDir,r.Name)
        if _,e=os.Lstat(alternate);e==nil{
            if _,e=os.Lstat(target);!os.IsNotExist(e){return nil,errors.New("conflicting enabled and disabled plugins")}
            target=alternate;disabled=true
        }else if !os.IsNotExist(e){return nil,e}
    }else if !os.IsNotExist(e){return nil,e}
    _,err=os.Lstat(target)
    if err==nil{
        old,e:=record(target,r.Name);if e!=nil{return nil,errors.New("refusing to replace unmanaged or invalid skill")}
        children,e:=bundleComponents(target);if e!=nil{return nil,e}
        if (len(children)>0)!=(r.Type=="plugin"){return nil,errors.New("existing entry has another type")}
        switch r.Action{
        case "enable","disable":
            if disabled==(r.Action=="disable"){return []Record{old},nil}
            dest:=root
            if !disabled{dest,e=checkedDir(home,true,".agenux-disabled");if e!=nil{return nil,e}}
            return []Record{old},os.Rename(target,filepath.Join(dest,r.Name))
        case "remove":
            trash,e:=os.MkdirTemp(home,".removed-");if e!=nil{return nil,e}
            if e=os.Rename(target,filepath.Join(trash,r.Name));e!=nil{os.Remove(trash);return nil,e}
            return []Record{old},os.RemoveAll(trash)
        case "install":
            if r.Source!=old.Source{return nil,errors.New("skill already installed from another source")}
            if r.Source!="local"{return []Record{old},nil}
        case "update":
            if old.Source=="local"{return nil,errors.New("reinstall the local directory to update this skill")}
            r.Source=old.Source
        default:return nil,ErrSkill
        }
    }else if !os.IsNotExist(err){return nil,err}else if r.Action!="install"{return nil,errors.New("skill is not installed")}
    replace:=err==nil
    stage,err:=os.MkdirTemp(home,".skill-");if err!=nil{return nil,err};defer os.RemoveAll(stage)
    if r.Type=="plugin"&&MarketplaceName(r.Source)==r.Name{
        err=downloadBundle(ctx,stage,r,get)
    }else if r.Source=="local"{
        err=writeLocal(stage,r)
    }else if name,repo,ref,dir:=SkillTree(r.Source);name!=""&&name==r.Name{
        _,err=download(ctx,stage,name,repo,ref,dir,r.Source,get)
    }else{_,err=download(ctx,stage,r.Name,r.Source,"","",r.Source,get)}
    if err!=nil{return nil,err}
    row,err:=record(stage,r.Name);if err!=nil{return nil,err}
    if replace{err=swapDirectories(stage,target)}else{err=os.Rename(stage,target)}
    if err!=nil{return nil,err}
    return []Record{row},nil
}
