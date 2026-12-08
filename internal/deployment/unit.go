// Package deployment builds installation artifacts without changing the host.
package deployment

import (
    "bytes"
    "encoding/xml"
    "errors"
    "path/filepath"
    "regexp"
    "strings"
)
var instancePattern=regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
type Unit struct{Instance,Binary,Config,Log string}
func(u Unit)validate()error{
    if !instancePattern.MatchString(u.Instance)||u.Instance=="discover"{return errors.New("invalid deployment instance")}
    for _,path:=range []string{u.Binary,u.Config,u.Log}{if !filepath.IsAbs(path)||filepath.Clean(path)!=path{return errors.New("deployment requires canonical absolute paths")};for _,r:=range path{if r<32||r==127{return errors.New("invalid deployment path")}}}
    return nil
}
func(u Unit)Label()string{if u.Instance=="default"{return "dev.agenux.subsystem"};return "dev.agenux.subsystem."+u.Instance}
func(u Unit)Name()string{if u.Instance=="default"{return "agenux.service"};return "agenux-"+u.Instance+".service"}
func xmlText(text string)string{var b bytes.Buffer;_=xml.EscapeText(&b,[]byte(text));return b.String()}
func systemdArgument(text string)string{
    text=strings.NewReplacer("\\","\\\\","\"","\\\"","%","%%","$","$$").Replace(text)
    return "\""+text+"\""
}
func(u Unit)Systemd()([]byte,error){
    if err:=u.validate();err!=nil{return nil,err}
    body:="[Unit]\nDescription=Agenux authenticated multi-user service\nAfter=network.target\n[Service]\nType=simple\nEnvironment=AGENUX_INSTANCE="+u.Instance+"\nExecStart="+systemdArgument(u.Binary)+" supervise --config "+systemdArgument(u.Config)+"\nRestart=on-failure\nRestartSec=10\nKillMode=control-group\nTimeoutStopSec=30\nUMask=0077\n[Install]\nWantedBy=multi-user.target\n"
    return []byte(body),nil
}
func(u Unit)Launchd()([]byte,error){
    if err:=u.validate();err!=nil{return nil,err}
    body:="<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n<plist version=\"1.0\"><dict>\n<key>Label</key><string>"+xmlText(u.Label())+"</string>\n<key>EnvironmentVariables</key><dict><key>AGENUX_INSTANCE</key><string>"+u.Instance+"</string></dict>\n<key>ProgramArguments</key><array><string>"+xmlText(u.Binary)+"</string><string>supervise</string><string>--config</string><string>"+xmlText(u.Config)+"</string></array>\n<key>RunAtLoad</key><true/><key>KeepAlive</key><true/><key>ThrottleInterval</key><integer>10</integer>\n<key>Umask</key><integer>63</integer>\n<key>StandardErrorPath</key><string>"+xmlText(u.Log)+"</string>\n</dict></plist>\n"
    return []byte(body),nil
}
