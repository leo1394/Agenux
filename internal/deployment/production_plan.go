package deployment

import (
    "agenux-cli/internal/execution"
    "bytes"
    "encoding/json"
    "io"
    "os"
    "syscall"
)
func ReadProductionPlan(path string)(ProductionPlan,error){
    var plan ProductionPlan
    if os.Geteuid()!=0||execution.ValidateAdministratorPath(path,false)!=nil{return plan,ErrInstallPlan}
    fd,err:=syscall.Open(path,syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0);if err!=nil{return plan,err};file:=os.NewFile(uintptr(fd),"production plan");defer file.Close()
    info,err:=file.Stat();if err!=nil||info.Mode().Perm()!=0600||info.Size()>65536||info.Sys().(*syscall.Stat_t).Nlink!=1{return plan,ErrInstallPlan}
    data,err:=io.ReadAll(io.LimitReader(file,65537));if err!=nil||len(data)>65536{return plan,ErrInstallPlan}
    decoder:=json.NewDecoder(bytes.NewReader(data));decoder.DisallowUnknownFields();if decoder.Decode(&plan)!=nil||decoder.Decode(new(any))!=io.EOF{return plan,ErrInstallPlan};return plan,nil
}
