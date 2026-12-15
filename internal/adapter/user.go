package adapter

import (
    "agenux-cli/internal/identity"
    "os"
    "path/filepath"
)

// Private interactive instances never enter the system execution broker.
// Profiles come from the owning account, never from a terminal request.
type UserProfile struct{
    Type string `json:"type"`
    Root string `json:"root"`
    Executable string `json:"executable"`
}
type userAdapter func(UserProfile,string)(Plan,error)

func(p UserProfile)Validate()error{
    if Lookup(p.Type).user==nil||!filepath.IsAbs(p.Root)||filepath.Clean(p.Root)!=p.Root||!filepath.IsLocal(p.Executable)||filepath.Clean(p.Executable)!=p.Executable{return ErrProfile}
    for _,name:=range []string{".","user","state","work","home","sessions"}{
        if identity.OwnedPath(filepath.Join(p.Root,name),os.ModeDir,true)!=nil{return ErrProfile}
    }
    path:=filepath.Join(p.Root,p.Executable)
    resolved,err:=filepath.EvalSymlinks(path)
    if err!=nil||resolved!=path||identity.OwnedPath(path,0,true)!=nil{return ErrProfile}
    st,err:=os.Stat(path);if err!=nil||st.Mode().Perm()&0100==0{return ErrProfile}
    return nil
}
func(p UserProfile)Plan(sid string)(Plan,error){
    if err:=p.Validate();err!=nil{return Plan{},err}
    if sid!=""&&!identity.ValidPrincipalID(sid){return Plan{},ErrProfile}
    return Lookup(p.Type).user(p,sid)
}
func codexUserPlan(p UserProfile,sid string)(Plan,error){
    bin:=filepath.Join(p.Root,p.Executable)
    home:=filepath.Join(p.Root,"home")
    plan:=Plan{Executable:bin,Directory:filepath.Join(p.Root,"work"),Session:sid}
    if sid!=""{
        home=filepath.Join(p.Root,"sessions",sid)
        if err:=os.Mkdir(home,0700);err!=nil&&!os.IsExist(err){return Plan{},err}
        if identity.OwnedPath(home,os.ModeDir,true)!=nil{return Plan{},ErrProfile}
        for _,name:=range []string{"auth.json","config.toml"}{
            src:=filepath.Join(p.Root,"home",name)
            dst:=filepath.Join(home,name)
            if _,err:=os.Lstat(src);os.IsNotExist(err){continue}
            if identity.OwnedPath(src,0,true)!=nil{return Plan{},ErrProfile}
            if err:=os.Symlink(src,dst);err!=nil&&!os.IsExist(err){return Plan{},err}
            if target,err:=os.Readlink(dst);err!=nil||target!=src{return Plan{},ErrProfile}
        }
        plan.Args=[]string{"--sandbox","workspace-write","--ask-for-approval","on-request"}
        if _,err:=os.Stat(filepath.Join(home,"sessions"));err==nil{plan.Args=append(plan.Args,"resume","--last")}
    }
    plan.Environment=[]string{"HOME="+filepath.Join(p.Root,"user"),"CODEX_HOME="+home,"PATH="+filepath.Dir(bin)+":/usr/local/bin:/usr/bin:/bin","TERM=xterm-256color","LANG=C.UTF-8"}
    return plan,nil
}
