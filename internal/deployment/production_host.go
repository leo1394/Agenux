package deployment

import (
    "agenux-cli/internal/execution"
    "bytes"
    "context"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "errors"
    "io"
    "os"
    "os/exec"
    "path/filepath"
    "runtime"
    "strings"
    "time"
)

// ProductionPlan is administrator-owned installation input, never an A2X
// request. Artifacts are immutable and hash-pinned; no shell commands are used.
type ManagementBinding struct{Version int;Instance,Config,ConfigSHA256 string}
type InstallArtifact struct{Source,Target,SHA256,PreviousSHA256 string;Mode uint32}
type ProductionPlan struct{
    Version int
    Instance,Directory,Binary,Config,PublicSocket,PreviousSocket string
    MigrationTool,MigrationToolSHA256,MigrationPlan,MigrationPlanSHA256,BinarySHA256,ConfigSHA256 string
    Artifacts []InstallArtifact
    Allowed []Account
}
type ProductionHost struct{plan ProductionPlan;ssh *SystemSSH;unit Unit;digest string}
func OpenProductionHost(plan ProductionPlan)(*ProductionHost,error){
    if os.Geteuid()!=0||plan.Version!=1||!instancePattern.MatchString(plan.Instance)||plan.Instance=="discover"||strings.HasPrefix(plan.Instance,"go-accept-")||len(plan.Artifacts)==0||len(plan.Artifacts)>32||len(plan.Allowed)==0{return nil,ErrInstallPlan}
    for _,path:=range []string{plan.Directory,plan.Binary,plan.Config,plan.MigrationTool,plan.MigrationPlan}{if !filepath.IsAbs(path)||filepath.Clean(path)!=path{return nil,ErrInstallPlan}}
    if execution.ValidateAdministratorPath(plan.Directory,true)!=nil||execution.ValidateAdministratorPath(plan.Binary,false)!=nil||execution.ValidateAdministratorPath(plan.Config,false)!=nil||execution.ValidateAdministratorPath(plan.MigrationTool,false)!=nil||execution.ValidateAdministratorPath(plan.MigrationPlan,false)!=nil{return nil,ErrInstallPlan}
    st,err:=os.Stat(plan.Directory);if err!=nil||st.Mode().Perm()!=0700{return nil,ErrInstallPlan}
    unit:=Unit{Instance:plan.Instance,Binary:plan.Binary,Config:plan.Config,Log:filepath.Join(plan.Directory,"supervisor.log")};if unit.validate()!=nil{return nil,ErrInstallPlan}
    for _,socket:=range []string{plan.PublicSocket,plan.PreviousSocket}{if !filepath.IsAbs(socket)||filepath.Clean(socket)!=socket||execution.ValidateAdministratorPath(filepath.Dir(socket),true)!=nil{return nil,ErrInstallPlan}}
    seen:=map[string]bool{};for _,a:=range plan.Artifacts{
        if seen[a.Target]||!planDigest.MatchString(a.SHA256)||a.PreviousSHA256!=""&&!planDigest.MatchString(a.PreviousSHA256)||a.Mode!=0600&&a.Mode!=0644&&a.Mode!=0755{return nil,ErrInstallPlan};seen[a.Target]=true
        if execution.ValidateAdministratorPath(a.Source,false)!=nil||execution.ValidateAdministratorPath(filepath.Dir(a.Target),true)!=nil||!filepath.IsAbs(a.Target)||filepath.Clean(a.Target)!=a.Target{return nil,ErrInstallPlan}
    }
    unitPath:="/Library/LaunchDaemons/"+unit.Label()+".plist";endpoint:="/private/etc/agenux-endpoints/"+plan.Instance+".json"
    if runtime.GOOS=="linux"{unitPath="/etc/systemd/system/"+unit.Name();endpoint="/etc/agenux-endpoints/"+plan.Instance+".json"}else if runtime.GOOS!="darwin"{return nil,ErrInstallPlan}
    managementBase:="/Library/Application Support/AgenuxSubsystem";if runtime.GOOS=="linux"{managementBase="/var/lib/agenux-deployment"};if plan.Instance!="default"{managementBase=filepath.Join(managementBase,"instances",plan.Instance)}
    managementPath:=filepath.Join(managementBase,"production.json")
    if filepath.Base(plan.Config)!="config.json"{return nil,ErrInstallPlan}
    expectedBinding,_:=json.Marshal(ManagementBinding{1,plan.Instance,plan.Config,plan.ConfigSHA256})
    foundBinding:=false
    foundUnit:=false
    for _,a:=range plan.Artifacts{if a.Target!=unitPath&&a.Target!=endpoint&&a.Target!=managementPath{return nil,ErrInstallPlan};if a.Target==managementPath{if a.SHA256!=hashBytes(expectedBinding)||a.Mode!=0600{return nil,ErrInstallPlan};foundBinding=true};if a.Target==unitPath{foundUnit=true;var expected []byte;var e error;if runtime.GOOS=="darwin"{expected,e=unit.Launchd()}else{expected,e=unit.Systemd()};if e!=nil||hashBytes(expected)!=a.SHA256{return nil,ErrInstallPlan}}}
    if !foundUnit||!foundBinding{return nil,ErrInstallPlan}
    for _,hash:=range []string{plan.MigrationToolSHA256,plan.MigrationPlanSHA256,plan.BinarySHA256,plan.ConfigSHA256}{if !planDigest.MatchString(hash){return nil,ErrInstallPlan}}
    ssh,err:=OpenSystemSSH();if err!=nil{return nil,err};raw,_:=json.Marshal(plan);sum:=sha256.Sum256(raw)
    return &ProductionHost{plan:plan,ssh:ssh,unit:unit,digest:hex.EncodeToString(sum[:])},nil
}
func(h *ProductionHost)Close()error{return h.ssh.Close()}
func(h *ProductionHost)PlanDigest()string{return h.digest}
func fileDigest(path string)(string,error){
    if execution.ValidateAdministratorPath(path,false)!=nil{return "",ErrInstallPlan}
    f,err:=os.Open(path);if err!=nil{return "",err};defer f.Close();st,err:=f.Stat();if err!=nil||st.Size()>268435456{return "",ErrInstallPlan}
    sum:=sha256.New();if _,err=io.Copy(sum,f);err!=nil{return "",err};return hex.EncodeToString(sum.Sum(nil)),nil
}
func(h *ProductionHost)run(ctx context.Context,binary string,args ...string)([]byte,error){return h.runBounded(ctx,30*time.Second,binary,args...)}
func(h *ProductionHost)runBounded(ctx context.Context,limit time.Duration,binary string,args ...string)([]byte,error){
    bounded,cancel:=context.WithTimeout(ctx,limit);defer cancel()
    command:=exec.CommandContext(bounded,binary,args...);command.Env=[]string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin","LC_ALL=C"};command.WaitDelay=time.Second
    output:=&installOutput{limit:65536};command.Stdout=output;command.Stderr=io.Discard
    if err:=command.Run();err!=nil{return nil,errors.New("INSTALL_HOST_COMMAND_FAILED")};return output.Bytes(),nil
}
type installOutput struct{bytes.Buffer;limit int}
func(o *installOutput)Write(data []byte)(int,error){if len(data)>o.limit-o.Len(){return 0,ErrInstallPlan};return o.Buffer.Write(data)}
func(h *ProductionHost)unitPath()string{if runtime.GOOS=="darwin"{return "/Library/LaunchDaemons/"+h.unit.Label()+".plist"};return "/etc/systemd/system/"+h.unit.Name()}
func(h *ProductionHost)stopped(ctx context.Context)error{
    if runtime.GOOS=="darwin"{
        // A nonzero launchctl exit alone is not evidence of absence. Require the
        // explicit service-not-found exit code and inspect no arbitrary stderr.
        command:=exec.CommandContext(ctx,"/bin/launchctl","print","system/"+h.unit.Label());command.Env=[]string{"PATH=/usr/bin:/bin"};command.WaitDelay=time.Second
        err:=command.Run();var status *exec.ExitError;if errors.As(err,&status)&&status.ExitCode()==113{return nil};return errors.New("OLD_SERVICE_NOT_CONFIRMED_UNLOADED")
    }
    if runtime.GOOS!="linux"{return ErrInstallPlan}
    raw,err:=h.run(ctx,"/usr/bin/systemctl","show",h.unit.Name(),"--property=ActiveState,SubState,MainPID,ControlPID","--no-pager");if err!=nil{return err}
    values:=map[string]string{};for _,line:=range strings.Split(strings.TrimSpace(string(raw)),"\n"){k,v,ok:=strings.Cut(line,"=");if ok{values[k]=v}}
    if values["ActiveState"]!="inactive"||values["SubState"]!="dead"||values["MainPID"]!="0"||values["ControlPID"]!="0"{return errors.New("OLD_SERVICE_NOT_CONFIRMED_STOPPED")};return nil
}
func(h *ProductionHost)Preflight(ctx context.Context,digest string)error{
    if digest!=h.digest{return ErrInstallPlan}
    if err:=h.pinned();err!=nil{return err}
    // Cold-cutover adapter: live draining is not inferred from attachmentCount
    // or scoped status. The operator must stop legacy writers before applying.
    if err:=h.stopped(ctx);err!=nil{return err}
    if _,err:=os.Lstat(h.plan.PreviousSocket);!os.IsNotExist(err){return errors.New("LEGACY_ENDPOINT_STILL_PRESENT")}
    hash,err:=fileDigest(h.plan.MigrationTool);if err!=nil||hash!=h.plan.MigrationToolSHA256{return ErrInstallPlan}
    for _,a:=range h.plan.Artifacts{hash,err:=fileDigest(a.Source);if err!=nil||hash!=a.SHA256{return ErrInstallPlan};actual,err:=fileDigest(a.Target);if a.PreviousSHA256==""{if _,e:=os.Lstat(a.Target);!os.IsNotExist(e){return ErrInstallPlan}}else if err!=nil||actual!=a.PreviousSHA256{return ErrInstallPlan}}
    report,err:=h.run(ctx,h.plan.Binary,"deployment","preflight","--config",h.plan.Config);if err!=nil{return err}
    var result struct{Scope,Instance string;ProductionRuntimeSupported bool};if json.Unmarshal(report,&result)!=nil||result.Scope!="production"||result.Instance!=h.plan.Instance||!result.ProductionRuntimeSupported{return errors.New("PRODUCTION_RUNTIME_NOT_ACCEPTED")}
    return h.data(ctx,"preflight")
}
func(h *ProductionHost)pinned()error{
    for path,expected:=range map[string]string{h.plan.Binary:h.plan.BinarySHA256,h.plan.Config:h.plan.ConfigSHA256,h.plan.MigrationPlan:h.plan.MigrationPlanSHA256,h.plan.MigrationTool:h.plan.MigrationToolSHA256}{hash,err:=fileDigest(path);if err!=nil||hash!=expected{return errors.New("INSTALL_PIN_CHANGED")}};return nil
}
func(h *ProductionHost)data(ctx context.Context,phase string)error{
    if err:=h.pinned();err!=nil{return err}
    switch phase{case "preflight","quiesce","seal-snapshot","convert-state","verify-new","rollback-check","rollback-state":default:return ErrInstallPlan}
    hash,err:=fileDigest(h.plan.MigrationTool);if err!=nil||hash!=h.plan.MigrationToolSHA256{return ErrInstallPlan}
    // Sealed dependency trees and UID copies can exceed a service-control
    // deadline. Keep a finite data-phase budget and honor parent cancellation.
    raw,err:=h.runBounded(ctx,15*time.Minute,h.plan.MigrationTool,phase,"--plan",h.plan.MigrationPlan);if err!=nil{return err}
    var receipt struct{Version int;Instance,Phase string;Passed bool}
    if json.Unmarshal(raw,&receipt)!=nil||receipt.Version!=1||receipt.Instance!=h.plan.Instance||receipt.Phase!=phase||!receipt.Passed{return errors.New("MIGRATION_RECEIPT_REJECTED")};return nil
}
func(h *ProductionHost)DenyIngress(ctx context.Context)error{
    if err:=h.captureIngress();err!=nil{return err}
    // Attempt every fence even when a pin or SSH configuration has changed.
    // A refusal to overwrite administrator state must not skip socket denial.
    markerErr:=h.admission(false)
    sshErr:=h.ssh.Apply(ctx,h.plan.Instance,h.plan.Binary,h.plan.PublicSocket,false)
    var socketErr error
    if _,err:=os.Lstat(h.plan.PublicSocket);!os.IsNotExist(err){
        if err!=nil{socketErr=err}else{access,e:=OpenSocketAccess(h.plan.PublicSocket,0);if e!=nil{socketErr=e}else{socketErr=access.Deny(ctx)}}
    }
    return errors.Join(markerErr,sshErr,socketErr)
}
func(h *ProductionHost)Apply(ctx context.Context,phase string)error{
    switch phase{
    case "deny-ingress":return h.DenyIngress(ctx)
    case "quiesce":if err:=h.stopped(ctx);err!=nil{return err};return h.data(ctx,phase)
    case "stop-old":return h.stopped(ctx)
    case "seal-snapshot","convert-state","verify-new":return h.data(ctx,phase)
    case "install-files":return h.installFiles()
    case "start-new":return h.start(ctx)
    case "publish-ingress":
        if err:=h.data(ctx,"verify-new");err!=nil{return err}
        if err:=h.admission(true);err!=nil{return err}
        access,err:=OpenSocketAccess(h.plan.PublicSocket,0);if err!=nil{return errors.Join(err,h.admission(false))}
        if err=access.Allow(ctx,h.plan.Allowed);err!=nil{return errors.Join(err,access.Deny(ctx),h.admission(false))}
        if err=h.ssh.Apply(ctx,h.plan.Instance,h.plan.Binary,h.plan.PublicSocket,true);err!=nil{return errors.Join(err,access.Deny(ctx),h.admission(false))};return nil
    };return ErrInstallPlan
}
func(h *ProductionHost)start(ctx context.Context)error{
    if err:=h.pinned();err!=nil{return err}
    if hash,err:=fileDigest(h.unitPath());err!=nil||!h.installedUnitHash(hash){return ErrInstallPlan}
    if runtime.GOOS=="darwin"{_,err:=h.run(ctx,"/bin/launchctl","bootstrap","system",h.unitPath());return err}
    if runtime.GOOS=="linux"{if _,err:=h.run(ctx,"/usr/bin/systemctl","daemon-reload");err!=nil{return err};_,err:=h.run(ctx,"/usr/bin/systemctl","start",h.unit.Name());return err};return ErrInstallPlan
}
func(h *ProductionHost)RollbackSafe(ctx context.Context,state InstallState)error{
    if err:=h.pinned();err!=nil{return err}
    // Never kill an unknown service when an installation failed before launch.
    if state.Completed>=7||state.Pending=="start-new"{
        if err:=h.stopped(ctx);err!=nil{
            if hash,e:=fileDigest(h.unitPath());e!=nil||!h.installedUnitHash(hash){return errors.New("SERVICE_IDENTITY_CHANGED")}
            if runtime.GOOS=="darwin"{if _,err=h.run(ctx,"/bin/launchctl","bootout","system/"+h.unit.Label());err!=nil{return err}}else{if _,err=h.run(ctx,"/usr/bin/systemctl","stop",h.unit.Name());err!=nil{return err}}
        }
    }
    if err:=waitServiceStopped(ctx,h.stopped);err!=nil{return err};return h.data(ctx,"rollback-check")
}
func waitServiceStopped(ctx context.Context,check func(context.Context)error)error{
    ctx,cancel:=context.WithTimeout(ctx,15*time.Second);defer cancel()
    for{
        if err:=ctx.Err();err!=nil{return err}
        if err:=check(ctx);err==nil{return nil}
        timer:=time.NewTimer(100*time.Millisecond)
        select{case <-ctx.Done():timer.Stop();return ctx.Err();case <-timer.C:}
    }
}
func(h *ProductionHost)Undo(ctx context.Context,phase string)error{
    switch phase{
    case "publish-ingress":return h.DenyIngress(ctx)
    case "deny-ingress":return h.restoreIngress(ctx)
    case "start-new","verify-new","quiesce","stop-old","seal-snapshot":return h.stopped(ctx)
    case "convert-state":return h.data(ctx,"rollback-state")
    case "install-files":return h.restoreFiles()
    };return ErrInstallPlan
}
// File replacement uses per-file durable old/next journals. An uncertain rename
// is reconciled by exact hashes; administrator edits are never overwritten.
func(h *ProductionHost)installFiles()error{
    for index,a:=range h.plan.Artifacts{
        path:=filepath.Join(h.plan.Directory,"artifact-"+strconvInstall(index)+".json")
        if err:=installArtifact(a,path,false);err!=nil{return err}
    };return nil
}
func(h *ProductionHost)restoreFiles()error{
    for i:=len(h.plan.Artifacts)-1;i>=0;i--{if err:=installArtifact(h.plan.Artifacts[i],filepath.Join(h.plan.Directory,"artifact-"+strconvInstall(i)+".json"),true);err!=nil{return err}};return nil
}
func strconvInstall(i int)string{const digits="0123456789";if i<10{return string(digits[i])};return string(digits[i/10])+string(digits[i%10])}

func(h *ProductionHost)installedUnitHash(hash string)bool{for _,a:=range h.plan.Artifacts{if a.Target==h.unitPath(){return hash==a.SHA256}};return false}

type ingressSnapshot struct{PlanDigest string;Original []byte}
func(h *ProductionHost)ingressSnapshot()(ingressSnapshot,error){
    var saved ingressSnapshot;path:=filepath.Join(h.plan.Directory,"ssh-before.json")
    raw,_,err:=h.ssh.File.readFile(path,2100000,true);if err!=nil{return saved,err}
    decoder:=json.NewDecoder(bytes.NewReader(raw));decoder.DisallowUnknownFields()
    if decoder.Decode(&saved)!=nil||decoder.Decode(new(any))!=io.EOF||saved.PlanDigest!=h.digest||len(saved.Original)>1048576{return saved,ErrInstallPlan};return saved,nil
}
func(h *ProductionHost)captureIngress()error{
    if _,err:=h.ingressSnapshot();err==nil{return nil}else if !os.IsNotExist(err){return err}
    original,err:=h.ssh.File.Read();if err!=nil{return err};raw,_:=json.Marshal(ingressSnapshot{h.digest,original})
    file:=&SSHFile{path:filepath.Join(h.plan.Directory,"ssh-before.json"),owner:0,lock:h.ssh.File.lock}
    return file.replace(file.path,raw,0600,0,0)
}
func(h *ProductionHost)restoreIngress(ctx context.Context)error{
    saved,err:=h.ingressSnapshot();if err!=nil{return err}
    disabled,err:=SSHConfig(saved.Original,h.plan.Instance,h.plan.Binary,h.plan.PublicSocket,false);if err!=nil{return err}
    return h.ssh.File.ApplyDurable(ctx,func(actual []byte)([]byte,error){
        if !bytes.Equal(actual,disabled)&&!bytes.Equal(actual,saved.Original){return nil,errors.New("SSH_ADMINISTRATOR_CHANGE_REFUSED")};return saved.Original,nil
    },h.ssh.Validate,h.ssh.Reload)
}
