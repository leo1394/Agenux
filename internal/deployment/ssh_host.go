package deployment

import (
    "context"
    "errors"
    "os"
    "os/exec"
    "path/filepath"
    "runtime"
    "time"
)

// SystemSSH is the privileged host adapter. Constructing it takes the durable
// installation lock but does not change configuration or reload the daemon.
type SystemSSH struct{File *SSHFile}
func OpenSystemSSH()(*SystemSSH,error){
    path:="/private/etc/ssh/sshd_config"
    if runtime.GOOS=="linux"{path="/etc/ssh/sshd_config"}else if runtime.GOOS!="darwin"{return nil,errors.New("unsupported SSH installation platform")}
    file,err:=OpenSSHFile(path);if err!=nil{return nil,err};return &SystemSSH{file},nil
}
func(h *SystemSSH)Validate(parent context.Context,data []byte)error{
    if h==nil||h.File==nil||h.File.lock==nil||os.Geteuid()!=0||len(data)>1048576{return errors.New("invalid privileged SSH validation")}
    file,err:=os.CreateTemp(filepath.Dir(h.File.path),".agenux-sshd-validate-");if err!=nil{return err};defer os.Remove(file.Name())
    if err=file.Chmod(0600);err==nil{_,err=file.Write(data)};closeErr:=file.Close();if err==nil{err=closeErr};if err!=nil{return err}
    ctx,cancel:=context.WithTimeout(parent,10*time.Second);defer cancel()
    command:=exec.CommandContext(ctx,"/usr/sbin/sshd","-t","-f",file.Name());command.Env=[]string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin","LC_ALL=C"};command.WaitDelay=time.Second
    if err=command.Run();err!=nil{return errors.New("sshd rejected configuration or validation was interrupted")};return nil
}
func(h *SystemSSH)Reload(parent context.Context)error{
    if h==nil||h.File==nil||h.File.lock==nil||os.Geteuid()!=0{return errors.New("invalid privileged SSH reload")}
    // macOS socket-activated sshd reads configuration for new connections.
    // Existing multiplexed SSH masters must not be killed to force a refresh.
    if runtime.GOOS=="darwin"{return nil}
    if runtime.GOOS!="linux"{return errors.New("unsupported SSH reload platform")}
    ctx,cancel:=context.WithTimeout(parent,15*time.Second);defer cancel()
    command:=exec.CommandContext(ctx,"/usr/bin/systemctl","reload","ssh.service");command.Env=[]string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin","LC_ALL=C"};command.WaitDelay=time.Second
    if err:=command.Run();err!=nil{return errors.New("SSH reload failed")};return nil
}
func(h *SystemSSH)Apply(ctx context.Context,instance,binary,socket string,enabled bool)error{
    return h.File.ApplyDurable(ctx,func(old []byte)([]byte,error){return SSHConfig(old,instance,binary,socket,enabled)},h.Validate,h.Reload)
}
func(h *SystemSSH)Recover(ctx context.Context)error{return h.File.Recover(ctx,h.Validate,h.Reload)}
func(h *SystemSSH)Close()error{return h.File.Close()}
