// Package identity owns OS-backed principal resolution shared by Agenux entry points.
package identity

import (
    "encoding/json"
    "errors"
    "io"
    "os"
    "os/user"
    "path/filepath"
    "regexp"
    "strconv"
    "syscall"
)

type Principal struct{
    UID uint32 `json:"uid"`
    Username string `json:"username"`
    ID string `json:"id"`
}
var principalID=regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

func ValidPrincipalID(id string)bool{return principalID.MatchString(id)}

func OwnedPath(path string,kind os.FileMode,private bool)error{
    st,err:=os.Lstat(path);if err!=nil{return err}
    stat,ok:=st.Sys().(*syscall.Stat_t)
    if !ok||stat.Uid!=uint32(os.Getuid())||st.Mode()&os.ModeType!=kind||st.Mode().Perm()&0022!=0{return errors.New("unsafe ingress path")}
    if private&&st.Mode().Perm()&0077!=0{return errors.New("ingress backend must be private")}
    return nil
}
func ReadPrincipals(path string)(map[uint32]Principal,error){
    if err:=OwnedPath(filepath.Dir(path),os.ModeDir,true);err!=nil{return nil,err}
    fd,err:=syscall.Open(path,syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0);if err!=nil{return nil,err}
    file:=os.NewFile(uintptr(fd),path);defer file.Close()
    st,err:=file.Stat();if err!=nil{return nil,err}
    stat:=st.Sys().(*syscall.Stat_t)
    if !st.Mode().IsRegular()||stat.Uid!=uint32(os.Getuid())||st.Mode().Perm()&0077!=0||st.Size()>65536{return nil,errors.New("unsafe principal mapping")}
    var config struct{LegacyPrincipalID string `json:"legacyPrincipalId"`;Principals []Principal `json:"principals"`}
    decoder:=json.NewDecoder(file);decoder.DisallowUnknownFields()
    if err=decoder.Decode(&config);err!=nil{return nil,err}
    var extra any;if decoder.Decode(&extra)!=io.EOF{return nil,errors.New("invalid principal mapping")}
    result:=map[uint32]Principal{};ids:=map[string]bool{}
    for _,p:=range config.Principals{
        if !principalID.MatchString(p.ID)||p.Username==""||ids[p.ID]{return nil,errors.New("invalid principal mapping")}
        if _,ok:=result[p.UID];ok{return nil,errors.New("duplicate principal UID")}
        account,err:=user.LookupId(strconv.FormatUint(uint64(p.UID),10))
        if err!=nil||account.Username!=p.Username{return nil,errors.New("principal account mismatch")}
        result[p.UID]=p;ids[p.ID]=true
    }
    if len(result)==0{return nil,errors.New("empty principal mapping")}
    return result,nil
}
