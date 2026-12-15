package platform

import (
    "errors"
    "os"
    "path/filepath"
    "syscall"
)

var ErrIsolation=errors.New("EXECUTION_ISOLATION_UNAVAILABLE")

func RootPath(path string,directory bool)error{
    if !filepath.IsAbs(path)||filepath.Clean(path)!=path{return ErrIsolation}
    st,err:=os.Lstat(path);if err!=nil{return ErrIsolation};stat,ok:=st.Sys().(*syscall.Stat_t)
    if !ok||stat.Uid!=0||st.Mode().Perm()&0022!=0||st.Mode()&(os.ModeSymlink|os.ModeSetuid|os.ModeSetgid)!=0||directory&&!st.IsDir()||!directory&&!st.Mode().IsRegular(){return ErrIsolation}
    if !NoExtendedACL(path){return ErrIsolation}
    if path!="/"{return RootPath(filepath.Dir(path),true)};return nil
}
