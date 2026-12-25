package main

import (
    "agenux-cli/internal/runtime"
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/deployment"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "path/filepath"
    "regexp"
    "runtime"
    "strings"
)
var deploymentDigest=regexp.MustCompile(`^[a-f0-9]{64}$`)
func validDeploymentScope(c candidateDeployment)bool{
    candidate:=c.Version==1&&c.Scope==""&&strings.HasPrefix(c.Core.InstanceName,"go-accept-")&&len(c.Principals)==0&&len(c.Pins)==0
    production:=c.Version==2&&c.Scope=="production"&&!strings.HasPrefix(c.Core.InstanceName,"go-accept-")&&c.Core.InstanceName!="discover"&&len(c.Principals)>0&&len(c.Principals)<=128&&len(c.Pins)>0&&len(c.Pins)<=1024
    if c.RuntimeOnly{return production&&len(c.Allowed)==0&&len(c.Principals)==1&&len(c.Tasks)==0&&adapter.Lookup(c.Core.AgentType).Text!=adapter.NoText}
    return candidate||production
}
func sameDeploymentPrincipals(a,b []identity.Principal)bool{
    if len(a)!=len(b){return false};index:=map[string]identity.Principal{};for _,p:=range a{if _,ok:=index[p.ID];ok{return false};index[p.ID]=p};for _,p:=range b{v,ok:=index[p.ID];if !ok||v.UID!=p.UID||v.Username!=p.Username{return false};delete(index,p.ID)};return len(index)==0
}
func pinnedDeploymentFile(path,expected string)error{
    if !deploymentDigest.MatchString(expected)||execution.ValidateAdministratorPath(path,false)!=nil{return errors.New("untrusted production runtime pin")}
    f,err:=os.Open(path);if err!=nil{return err};defer f.Close();st,err:=f.Stat();if err!=nil||st.Size()>agentruntime.MaxRuntimeBinarySize{return errors.New("invalid production runtime file")};sum:=sha256.New();if _,err=io.Copy(sum,f);err!=nil{return err};if hex.EncodeToString(sum.Sum(nil))!=expected{return fmt.Errorf("production runtime pin changed: %q",path)};return nil
}
func verifyProductionPins(c candidateDeployment,profiles []execution.IsolatedProfile)error{
    required:=map[string]bool{c.Binary:true,c.BrokerBinary:true,c.Policy:true};principals:=map[string]bool{}
    for _,p:=range c.Principals{if p.UID==0||p.Username==""||!identity.ValidPrincipalID(p.ID)||principals[p.ID]{return errors.New("invalid production principal plan")};principals[p.ID]=true}
    for _,profile:=range profiles{
        if t:=profile.TaskExecutor;t!=nil{for _,a:=range c.Allowed{if a.UID==t.UID{return errors.New("delegated task executor cannot be an admitted login")}}}
        if !profile.SSHLogin{continue}
        matched:=false
        for _,principal:=range c.Principals{
            if principal.ID==profile.Principal && principal.Username==profile.Username && principal.UID==profile.UID{
                for _,a:=range c.Allowed{if a.UID==principal.UID && a.Name==principal.Username{matched=true;break}}
            }
        }
        if !matched{return errors.New("SSH execution profile does not match admitted login")}
    }
    for _,p:=range profiles{if !principals[p.Principal]{return errors.New("unplanned execution principal")};delete(principals,p.Principal);required[p.Native.Executable]=true;if adapter.Lookup(p.Native.Type).UsesBridge(){required[p.Native.PiEntry]=true;required[p.Native.Bridge]=true};for _,t:=range p.Tasks{if t.Protocol=="native"{continue};required[t.Executable]=true;if t.PDFExecutable!=""{required[t.PDFExecutable]=true;required[t.PDFInfo()]=true}}}
    if len(principals)!=0{return errors.New("production principal lacks execution profile")}
    for path:=range required{if _,ok:=c.Pins[path];!ok{return fmt.Errorf("missing production runtime pin: %q",path)}}
    for path,hash:=range c.Pins{if err:=pinnedDeploymentFile(path,hash);err!=nil{return err}};return nil
}
// Production preparation validates fixed identities and runtime artifacts. It
// does not claim data conversion or a successful cutover; those are separate
// durable installer phases and post-start acceptance.
func productionDeploymentCommand(args []string,out io.Writer)error{
    if len(args)!=3||args[1]!="--config"||(args[0]!="preflight"&&args[0]!="unit"&&args[0]!="management-binding"){return errors.New("usage: agenux deployment preflight|unit|management-binding --config ROOT_OWNED_JSON")}
    c,err:=readCandidateDeployment(args[2]);if err!=nil{return err};if c.Scope!="production"{return errors.New("production deployment required")}
    configured,uid,gid,_,err:=deploymentRuntime(c,false);if err!=nil{return err}
    if args[0]=="preflight"{return json.NewEncoder(out).Encode(map[string]any{"scope":"production","instance":c.Core.InstanceName,"instanceId":c.Core.InstanceID,"productionRuntimeSupported":true,"controlUid":uid,"controlGid":gid,"executionProfiles":len(configured.Profiles),"dataMigrationVerified":false,"servicesChanged":false})}
    if args[0]=="management-binding"{if filepath.Base(args[2])!="config.json"{return errors.New("management binding requires config.json")};raw,e:=os.ReadFile(args[2]);if e!=nil{return e};sum:=sha256.Sum256(raw);data,e:=json.Marshal(deployment.ManagementBinding{Version:1,Instance:c.Core.InstanceName,Config:args[2],ConfigSHA256:hex.EncodeToString(sum[:])});if e!=nil{return e};_,e=out.Write(data);return e}
    unit:=deployment.Unit{Instance:c.Core.InstanceName,Binary:c.Binary,Config:args[2],Log:filepath.Join(filepath.Dir(args[2]),"supervisor.log")};var data []byte;if runtime.GOOS=="darwin"{data,err=unit.Launchd()}else if runtime.GOOS=="linux"{data,err=unit.Systemd()}else{return errors.New("unsupported platform")};if err!=nil{return err};_,err=out.Write(data);return err
}
