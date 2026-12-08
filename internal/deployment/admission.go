package deployment

import (
    "agenux-cli/internal/execution"
    "bytes"
    "encoding/json"
    "errors"
    "os"
    "path/filepath"
)
// The installer writes this pin only after data verification. Supervisor
// readiness alone must not grant local admission before transaction publish.
type Admission struct{Version int;Instance,ConfigSHA256,BinarySHA256 string}
func AdmissionReady(config,binary,instance string)(bool,error){
    path:=filepath.Join(filepath.Dir(config),"admission.json")
    if _,err:=os.Lstat(path);os.IsNotExist(err){return false,nil}else if err!=nil{return false,err}
    if execution.ValidateAdministratorPath(path,false)!=nil{return false,ErrInstallPlan};raw,err:=os.ReadFile(path);if err!=nil||len(raw)>4096{return false,ErrInstallPlan};var value Admission
    if json.Unmarshal(raw,&value)!=nil||value.Version!=1||value.Instance!=instance{return false,ErrInstallPlan}
    a,err:=fileDigest(config);if err!=nil{return false,err};b,err:=fileDigest(binary);if err!=nil{return false,err};if value.ConfigSHA256!=a||value.BinarySHA256!=b{return false,errors.New("ADMISSION_PIN_CHANGED")};return true,nil
}
func(h *ProductionHost)admission(enable bool)error{
    path:=filepath.Join(filepath.Dir(h.plan.Config),"admission.json");files:=&SSHFile{path:path,owner:0,lock:h.ssh.File.lock}
    expected,_:=json.Marshal(Admission{1,h.plan.Instance,h.plan.ConfigSHA256,h.plan.BinarySHA256})
    actual,_,err:=files.readFile(path,4096,true);if err!=nil&&!os.IsNotExist(err){return err}
    if err==nil&&!bytes.Equal(actual,expected){return errors.New("ADMISSION_PIN_CHANGED")}
    if !enable{if os.IsNotExist(err){return nil};if err=os.Remove(path);err!=nil{return err};return files.syncDirectory()}
    if err==nil{return nil};return files.replace(path,expected,0600,0,0)
}
