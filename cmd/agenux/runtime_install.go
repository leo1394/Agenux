package main

import (
    "context"
    "agenux-cli/internal/extension"
    "encoding/json"
    "errors"
    "flag"
    "fmt"
    "os"
    "os/exec"
    "path/filepath"
    "regexp"
    "strings"
)

func installPiRuntime(self string, args []string) error {
    options := flag.NewFlagSet("runtime install",flag.ContinueOnError)
    file := options.String("r","","requirements file")
    agent := options.String("agent","pi","agent type")
    search:=options.String("search","","search skills or marketplace plugins")
    market:=options.String("marketplace","","GitHub marketplace repository")
    if err := options.Parse(args); err != nil { return err }
    if options.NArg()!=0 || *agent!="pi" { return errors.New("usage: agenux runtime install [--agent pi] [-r FILE]") }
    ctx:=context.Background()
    if *search!="" {
        if *file!=""{return errors.New("use search separately from installation")}
        if *market!=""{
            links,err:=extension.SearchMarketplace(ctx,*market,*search,extension.Fetch)
            if err!=nil{return err};for _,link:=range links{fmt.Println(link)};return nil
        }
        rows,err:=extension.Search(ctx,*search,extension.Fetch)
        if err!=nil{return err};for _,row:=range rows{fmt.Printf("https://github.com/%s#%s\n",row.Source,row.Name)};return nil
    }
    if *market!=""{return errors.New("--marketplace requires --search QUERY")}
    if *file=="" {
        *file=filepath.Join(filepath.Dir(self),"..","libexec","agenux","requirements.txt")
        if _,err:=os.Stat(*file); os.IsNotExist(err) && filepath.Base(filepath.Dir(self))=="build" {
            *file=filepath.Join(filepath.Dir(self),"..","requirements.txt")
        }
    }
    data,err:=os.ReadFile(*file)
    if err!=nil {return err}
    skills:=[]string{}
    type remoteEntry struct{link string;plugin bool}
    var remote []remoteEntry
    section:=""
    version:=""
    pin:=regexp.MustCompile(`^pi-agent==([0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.+-]+)?)$`)
    for i,line:=range strings.Split(string(data),"\n") {
        line=strings.TrimSpace(line)
        if line=="" || strings.HasPrefix(line,"#") {continue}
        switch line {
        case "[agent]", "[skills]", "[plugins]":
            section=line
            continue
        }
        if strings.HasPrefix(line,"[") {return fmt.Errorf("%s:%d: unknown section %q",*file,i+1,line)}
        if section=="[plugins]" || (section=="[skills]" && strings.HasPrefix(line,"https://")) {remote=append(remote,remoteEntry{line,section=="[plugins]"});continue}
        if section=="[skills]" || (section=="" && strings.HasPrefix(line,"skill ")) {
            path:=line
            if section=="" {path=strings.TrimSpace(strings.TrimPrefix(line,"skill "))}
            if !filepath.IsAbs(path) {path=filepath.Join(filepath.Dir(*file),path)}
            path,err=filepath.Abs(path)
            if err!=nil{return err}
            st,err:=os.Stat(filepath.Join(path,"SKILL.md"))
            if err!=nil || !st.Mode().IsRegular(){return fmt.Errorf("invalid skill directory: %s",path)}
            skills=append(skills,path)
            continue
        }
        match:=pin.FindStringSubmatch(line)
        if version!="" || (line!="pi-agent" && match==nil) {return fmt.Errorf("%s:%d: duplicate or unsupported requirement %q",*file,i+1,line)}
        version="latest"
        if match!=nil {version=match[1]}
    }
    if version=="" {return errors.New("requirements file must include pi-agent")}
    home:=os.Getenv("AGENUX_HOME")
    if home=="" {userHome,err:=os.UserHomeDir();if err!=nil{return err};home=filepath.Join(userHome,".agenux")}
    dir:=filepath.Join(home,"runtime","pi")
    if err=os.MkdirAll(dir,0700);err!=nil{return err}
    for _,entry:=range remote{paths,e:=extension.InstallLink(ctx,home,entry.link,entry.plugin,extension.Fetch);if e!=nil{return fmt.Errorf("%s: %w",entry.link,e)};skills=append(skills,paths...)}
    manifest:=filepath.Join(dir,"package.json")
    f,err:=os.OpenFile(manifest,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600)
    if err==nil {_,err=f.WriteString("{\"private\":true}\n");closeErr:=f.Close();if err!=nil{return err};if closeErr!=nil{return closeErr}} else if !os.IsExist(err){return err}
    cmd:=exec.Command("bun","add","--ignore-scripts","@earendil-works/pi-coding-agent@"+version)
    cmd.Dir=dir
    cmd.Stdin,cmd.Stdout,cmd.Stderr=os.Stdin,os.Stdout,os.Stderr
    if err=cmd.Run();err!=nil{return err}
    tmp,err:=os.CreateTemp(home,".skills-*")
    if err!=nil{return err}
    defer os.Remove(tmp.Name())
    err=json.NewEncoder(tmp).Encode(skills)
    closeErr:=tmp.Close()
    if err!=nil{return err}
    if closeErr!=nil{return closeErr}
    return os.Rename(tmp.Name(),filepath.Join(home,"skills.json"))
}
