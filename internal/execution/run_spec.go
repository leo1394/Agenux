package execution

import (
    "agenux-cli/internal/platform"
    "encoding/hex"
    "encoding/json"
    "os"
    "path/filepath"
    "regexp"
    "strings"
    "syscall"
)

type RunSpec struct{Socket,Token,Catalog string}
var toolIdentifier=regexp.MustCompile(`^[a-zA-Z][\w-]{0,63}$`)
func catalogNames(catalog string)([]string,error){
    if len(catalog)>32768{return nil,ErrChannel}
    var tools []struct{Name string `json:"name"`;Description *string `json:"description"`;InputSchema struct{Type string `json:"type"`} `json:"inputSchema"`}
    if json.Unmarshal([]byte(catalog),&tools)!=nil||tools==nil||len(tools)>64{return nil,ErrChannel}
    names:=[]string{};seen:=map[string]bool{}
    for _,tool:=range tools{if !toolIdentifier.MatchString(tool.Name)||tool.Name=="read_release_log"||seen[tool.Name]||tool.Description==nil||tool.InputSchema.Type!="object"{return nil,ErrChannel};seen[tool.Name]=true;names=append(names,tool.Name)};return names,nil
}
func channelRoot(path string,uid uint32)error{
    if !filepath.IsAbs(path)||filepath.Clean(path)!=path||platform.RootPath(filepath.Dir(path),true)!=nil{return ErrIsolation}
    st,err:=os.Lstat(path);if err!=nil{return ErrIsolation};stat,ok:=st.Sys().(*syscall.Stat_t)
    if !ok||!st.IsDir()||stat.Uid!=uid||st.Mode().Perm()!=0711||!platform.NoExtendedACL(path){return ErrIsolation};return nil
}
func (p *IsolatedPolicy) validateRun(run *RunSpec)error{
    if run==nil{return nil}
    if p.channelRoot==""||channelRoot(p.channelRoot,p.controlUID)!=nil{return ErrIsolation}
    directory:=filepath.Dir(run.Socket)
    if filepath.Dir(directory)!=p.channelRoot||!strings.HasPrefix(filepath.Base(directory),"agenux-run-")||filepath.Base(run.Socket)!="tool.sock"||filepath.Clean(run.Socket)!=run.Socket{return ErrIsolation}
    for _,path:=range []string{directory,run.Socket}{
        st,err:=os.Lstat(path);if err!=nil{return ErrIsolation};stat,ok:=st.Sys().(*syscall.Stat_t);if !ok||stat.Uid!=p.controlUID||!platform.NoExtendedACL(path){return ErrIsolation}
        if path==directory{if !st.IsDir()||st.Mode().Perm()!=0711{return ErrIsolation}}else if st.Mode()&os.ModeSocket==0||st.Mode().Perm()!=0666{return ErrIsolation}
    }
    token,err:=hex.DecodeString(run.Token);if err!=nil||len(token)!=32{return ErrIsolation}
    if _,err=catalogNames(run.Catalog);err!=nil{return ErrIsolation};return nil
}
