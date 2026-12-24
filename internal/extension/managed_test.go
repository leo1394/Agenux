package extension

import (
    "context"
    "os"
    "path/filepath"
    "testing"
)

func TestManagedSkillsLifecycle(t *testing.T){
    ctx:=context.Background()
    for agent,path:=range map[string]string{"pi":"installed-skills","opencode":".config/opencode/skills","opencode-xdg":"opencode/skills","codex":".agents/skills"}{
        t.Run(agent,func(t *testing.T){
            home:=t.TempDir();src:=t.TempDir()
            if err:=os.Chmod(home,0700);err!=nil{t.Fatal(err)}
            run:=func(req Request)[]Record{
                rows,err:=Manage(ctx,home,agent,req,nil);if err!=nil{t.Fatal(err)}
                return rows
            }
            if len(run(Request{Action:"list"}))!=0{t.Fatal("nonempty")}
            install:=func(body string)Record{
                if err:=os.WriteFile(filepath.Join(src,"SKILL.md"),[]byte("---\nname: example\ndescription: example skill\n---\n"+body),0600);err!=nil{t.Fatal(err)}
                req,err:=Local(src);if err!=nil{t.Fatal(err)}
                return run(req)[0]
            }
            if err:=os.WriteFile(filepath.Join(src,"tool"),[]byte("fixture"),0700);err!=nil{t.Fatal(err)}
            first:=install("first")
            target:=filepath.Join(home,path,"example")
            if st,err:=os.Stat(filepath.Join(target,"tool"));err!=nil||st.Mode().Perm()!=0700{t.Fatal(st,err)}
            if first.Tree==install("second").Tree{t.Fatal("revision unchanged")}
            if rows:=run(Request{Action:"list"});len(rows)!=1||rows[0].Name!="example"||rows[0].Source!="local"{t.Fatal(rows)}
            if agent=="pi"{if dirs,err:=Installed(home);err!=nil||len(dirs)!=1{t.Fatal(dirs,err)}}
            run(Request{Action:"remove",Name:"example"})
            if _,err:=os.Lstat(target);!os.IsNotExist(err){t.Fatal(err)}
            if err:=os.Mkdir(target,0700);err!=nil{t.Fatal(err)}
            if _,err:=Manage(ctx,home,agent,Request{Action:"remove",Name:"example"},nil);err==nil{t.Fatal("unmanaged removal")}
        })
    }
}

func TestManagedGitHubUpdate(t *testing.T){
    home:=t.TempDir();os.Chmod(home,0700)
    req:=Request{Action:"install",Name:"example",Source:"org/repo"}
    ctx:=context.Background()
    for _,kind:=range []string{"pi","codex","opencode"}{
        req.Action="install"
        if _,err:=Manage(ctx,home,kind,req,repositoryFixture(t,false));err!=nil{t.Fatal(err)}
        req.Action="update"
        if _,err:=Manage(ctx,home,kind,req,repositoryFixture(t,true));err==nil{t.Fatal("accepted corrupt update")}
        if rows,err:=Manage(ctx,home,kind,Request{Action:"list"},nil);err!=nil||len(rows)!=1{t.Fatal("lost original",err)}
        if _,err:=Manage(ctx,home,kind,req,repositoryFixture(t,false));err!=nil{t.Fatal(err)}
    }
}

func TestManagedRejectsLinks(t *testing.T){
    home:=t.TempDir();os.Chmod(home,0700)
    if err:=os.Symlink(t.TempDir(),filepath.Join(home,".agents"));err!=nil{t.Fatal(err)}
    if _,err:=Local(home);err==nil{t.Fatal("source symlink accepted")}
    if _,err:=Manage(context.Background(),home,"codex",Request{Action:"install",Name:"example",Source:"org/repo"},repositoryFixture(t,false));err==nil{t.Fatal("target symlink accepted")}
}
