package main

import (
    "agenux-cli/internal/deployment"
    "agenux-cli/internal/execution"
    "agenux-cli/internal/identity"
    "context"
    "encoding/json"
    "errors"
    "io"
    "net"
    "os"
    "path/filepath"
    "runtime"
    "syscall"
    "time"
)

// The candidate proxy pins both the protected path and kernel peer identity.
// No caller-provided principal or trust header is added to the protocol.
func candidateConnection(path string)(*net.UnixConn,error){
    if !filepath.IsAbs(path)||filepath.Clean(path)!=path||execution.ValidateAdministratorPath(filepath.Dir(path),true)!=nil{return nil,errors.New("untrusted candidate endpoint parent")}
    info,err:=os.Lstat(path);if err!=nil{return nil,err};stat,ok:=info.Sys().(*syscall.Stat_t)
    if !ok||info.Mode()&os.ModeType!=os.ModeSocket||stat.Uid!=0{return nil,errors.New("untrusted candidate endpoint")}
    connection,err:=net.DialTimeout("unix",path,5*time.Second);if err!=nil{return nil,err};peer:=connection.(*net.UnixConn)
    raw,err:=peer.SyscallConn();if err!=nil{peer.Close();return nil,err};var uid uint32;var credentialErr error
    err=raw.Control(func(fd uintptr){uid,credentialErr=identity.PeerUID(int(fd))})
    if err!=nil||credentialErr!=nil||uid!=0{peer.Close();return nil,errors.New("candidate endpoint identity mismatch")};return peer,nil
}
func candidateStdio(path string,input io.Reader,output io.Writer)error{
    if os.Geteuid()==0{return errors.New("candidate client requires authenticated non-root user")}
    peer,err:=candidateConnection(path);if err!=nil{return err};defer peer.Close()
    go func(){_,_=io.Copy(peer,input);_=peer.CloseWrite()}()
    _,err=io.Copy(output,peer);return err
}
func candidateDeploymentCommand(args []string,output io.Writer)error{
    usage:=errors.New("usage: agenux candidate-deployment preflight|unit|ssh-enable|ssh-disable --config ABS; or ssh-recover")
    if len(args)==1&&args[0]=="ssh-recover"{
        host,err:=deployment.OpenSystemSSH();if err!=nil{return err};defer host.Close();ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel();return host.Recover(ctx)
    }
    if len(args)!=3||args[1]!="--config"{return usage}
    action:=args[0];if action!="preflight"&&action!="unit"&&action!="ssh-enable"&&action!="ssh-disable"{return usage}
    config,err:=readCandidateDeployment(args[2]);if err!=nil{return err};if config.Scope=="production"{return errors.New("use deployment for production preparation")}
    configRuntime,uid,gid,_,err:=candidateRuntime(config);if err!=nil{return err}
    unit:=deployment.Unit{Instance:config.Core.InstanceName,Binary:config.Binary,Config:args[2],Log:filepath.Join(filepath.Dir(args[2]),"supervisor.log")}
    if action=="preflight"{
        // Metadata only: no MFA key read, core/store open, socket or host writes.
        return json.NewEncoder(output).Encode(map[string]any{"scope":"isolated-candidate-only","instance":config.Core.InstanceName,"controlUid":uid,"controlGid":gid,"executionProfiles":len(configRuntime.Profiles),"publicSocket":config.PublicSocket,"brokerSocket":config.BrokerSocket,"productionCutoverReady":false})
    }
    if action=="unit"{var data []byte;if runtime.GOOS=="darwin"{data,err=unit.Launchd()}else if runtime.GOOS=="linux"{data,err=unit.Systemd()}else{return errors.New("unsupported platform")};if err!=nil{return err};_,err=output.Write(data);return err}
    if action=="ssh-enable"{
        marker,err:=os.Lstat(filepath.Join(filepath.Dir(args[2]),"ready"));if err!=nil{return err}
        stat,ok:=marker.Sys().(*syscall.Stat_t);if !ok||!marker.Mode().IsRegular()||stat.Uid!=0||marker.Mode().Perm()&0022!=0{return errors.New("candidate not ready")}
        connection,err:=candidateConnection(config.PublicSocket);if err!=nil{return err};connection.Close()
    }
    host,err:=deployment.OpenSystemSSH();if err!=nil{return err};defer host.Close()
    ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
    return host.File.ApplyDurable(ctx,func(old []byte)([]byte,error){return deployment.CandidateSSHConfig(old,config.Core.InstanceName,config.Binary,config.PublicSocket,action=="ssh-enable")},host.Validate,host.Reload)
}
