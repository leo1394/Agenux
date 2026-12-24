package main

import (
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "path/filepath"
    "regexp"
    "runtime"
    "strings"
    "text/tabwriter"
    "time"
)

type serviceInspection struct {
    Name string `json:"name"`
    Agent *string `json:"agent"`
    Transport *string `json:"transport"`
    State string `json:"state"`
    MFA *bool `json:"mfa"`
    Boot *bool `json:"boot"`
    Error string `json:"error,omitempty"`
}
type managementReader struct {
    base,units string
    linux bool
    owner uint32
    query func(string,...string)([]byte,error)
}
func hostManagementReader()managementReader{
    m:=managementReader{base:"/Library/Application Support/AgenuxSubsystem",units:"/Library/LaunchDaemons",linux:runtime.GOOS=="linux",owner:0,query:managementQuery}
    if m.linux{m.base="/var/lib/agenux-deployment";m.units="/etc/systemd/system"}
    return m
}
func managementQuery(name string,args ...string)([]byte,error){
    ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
    command:=exec.CommandContext(ctx,name,args...);command.WaitDelay=time.Second
    var output managementOutput;command.Stdout=&output
    err:=command.Run();if ctx.Err()!=nil{return nil,ctx.Err()};return output.data,err
}
type managementOutput struct{data []byte}
func(w *managementOutput)Write(p []byte)(int,error){
    if len(w.data)+len(p)>65536{return 0,errors.New("service status output too large")}
    w.data=append(w.data,p...);return len(p),nil
}
func(m managementReader)paths(name string)(string,string,string,error){
    if !instanceNamePattern.MatchString(name)||name=="discover"{return "","","",errors.New("invalid instance name")}
    base,label:=m.base,"dev.agenux.subsystem";unit:="agenux.service"
    if name!="default"{base=filepath.Join(base,"instances",name);label+="."+name;unit="agenux-"+name+".service"}
    resolved,err:=resolvedManagementBase(base,name,m.owner);if err!=nil{return "","","",err};base=resolved
    if m.linux{return base,filepath.Join(m.units,unit),unit,nil}
    return base,filepath.Join(m.units,label+".plist"),label,nil
}
func(m managementReader)running(label string)(bool,error){
    var err error
    if m.linux{_,err=m.query("/usr/bin/systemctl","is-active","--quiet",label)}else{_,err=m.query("/bin/launchctl","print","system/"+label)}
    if err==nil{return true,nil}
    var exit *exec.ExitError
    if errors.As(err,&exit){code:=exit.ExitCode();if (m.linux&&(code==3||code==4))||(!m.linux&&code==113){return false,nil}}
    return false,err
}
func(m managementReader)boot(label string)(bool,error){
    if m.linux{
        _,err:=m.query("/usr/bin/systemctl","is-enabled","--quiet",label)
        if err==nil{return true,nil};var exit *exec.ExitError;if errors.As(err,&exit)&&(exit.ExitCode()==1||exit.ExitCode()==4){return false,nil};return false,err
    }
    data,err:=m.query("/bin/launchctl","print-disabled","system");if err!=nil{return false,err}
    disabled:=regexp.MustCompile(`"`+regexp.QuoteMeta(label)+`"\s*=>\s*(true|disabled)\b`)
    return !disabled.Match(data),nil
}
func trustedServiceFile(path string,owner uint32)error{
    if err:=trustedDiscoveryPath(path,owner);err!=nil{return err}
    st,err:=os.Lstat(path);if err!=nil{return err};if !st.Mode().IsRegular(){return errors.New("invalid service file")};return nil
}
func(m managementReader)inspect(name string)(serviceInspection,error){
    row:=serviceInspection{Name:name,State:"unknown"}
    base,unit,label,err:=m.paths(name);if err!=nil{return row,err}
    if err=trustedServiceFile(unit,m.owner);err!=nil{return row,err}
    c,err:=readDiscoveryConfig(filepath.Join(base,"config.json"),m.owner);if err!=nil{return row,err}
    if c.systemName!=name{return row,errors.New("system instance name mismatch")}
    agent,transport:=c.Agent,c.Transport
    if !identifier.MatchString(agent)||(transport!="subsystem"&&transport!="stdio"&&transport!="https"){return row,errors.New("invalid service configuration")}
    row.Agent=&agent;row.Transport=&transport;row.MFA=&c.MFA
    boot,err:=m.boot(label);if err!=nil{return row,err};row.Boot=&boot
    active,err:=m.running(label);if err!=nil{return row,err}
    row.State="stopped";if active{row.State="starting/unhealthy";if e:=trustedServiceFile(filepath.Join(base,"ready"),m.owner);e==nil{row.State="running"}else if !os.IsNotExist(e){return row,e}}
    return row,nil
}
func(m managementReader)rows()([]serviceInspection,error){
    rows:=[]serviceInspection{}
    if err:=trustedDiscoveryPath(m.base,m.owner);err!=nil{if os.IsNotExist(err){return rows,nil};return nil,err}
    names:=[]string{"default"};nested:=filepath.Join(m.base,"instances")
    if err:=trustedDiscoveryPath(nested,m.owner);err==nil{
        entries,e:=os.ReadDir(nested);if e!=nil{return nil,e};if len(entries)>1024{return nil,errors.New("too many instance directories")}
        for _,entry:=range entries{if entry.IsDir()&&entry.Name()!="default"&&entry.Name()!="discover"&&instanceNamePattern.MatchString(entry.Name()){names=append(names,entry.Name())}}
    }else if !os.IsNotExist(err){return nil,err}
    for _,name:=range names{
        _,unit,_,_:=m.paths(name);if _,err:=os.Lstat(unit);os.IsNotExist(err){continue}
        row,err:=m.inspect(name);if err!=nil{row.Error="Unable to inspect registered service"}
        rows=append(rows,row)
    }
    return rows,nil
}
func instanceInventory(args []string,out io.Writer)error{
    structured:=false
    if len(args)==1&&(args[0]=="--help"||args[0]=="-h"){_,err:=fmt.Fprintln(out,"Usage: agenux instances [--json] [--accessible]");return err}
    if len(args)==1&&args[0]=="--json"{structured=true}else if len(args)!=0{return errors.New("usage: agenux instances [--json] [--accessible]")}
    if os.Geteuid()!=0{return errors.New("This operation requires sudo")}
    rows,err:=hostManagementReader().rows();if err!=nil{return err}
    if structured{return json.NewEncoder(out).Encode(map[string]any{"instances":rows})}
    if len(rows)==0{_,err=fmt.Fprintln(out,"No registered instances");return err}
    return writeInstanceTable(out,rows)
}
func writeInstanceTable(out io.Writer,rows []serviceInspection)error{
    table:=tabwriter.NewWriter(out,0,0,2,' ',0)
    fmt.Fprintln(table,"NAME\tAGENT\tTRANSPORT\tSTATE\tMFA\tBOOT")
    for _,row:=range rows{fmt.Fprintf(table,"%s\t%s\t%s\t%s\t%s\t%s\n",row.Name,inspectionString(row.Agent),inspectionString(row.Transport),row.State,inspectionBool(row.MFA),inspectionBool(row.Boot))}
    return table.Flush()
}
func inspectionString(value *string)string{if value==nil{return "unknown"};return strings.NewReplacer("\n"," ","\t"," ").Replace(*value)}
func inspectionBool(value *bool)string{if value==nil{return "unknown"};if *value{return "on"};return "off"}

func(m managementReader)status(name string,out io.Writer)error{
    base,unit,label,err:=m.paths(name);if err!=nil{return err}
    installed:=true
    if err=trustedServiceFile(unit,m.owner);err!=nil{if !os.IsNotExist(err){return err};installed=false}
    active,err:=m.running(label);if err!=nil{return err}
    state:="not installed";if installed{state="stopped"}
    if active{state="starting or unhealthy";if e:=trustedServiceFile(filepath.Join(base,"ready"),m.owner);e==nil{state="running"}else if !os.IsNotExist(e){return e}}
    fmt.Fprintln(out,"State: "+state)
    if installed{boot,e:=m.boot(label);if e!=nil{return e};text:="disabled";if boot{text="enabled"};fmt.Fprintln(out,"Start at boot: "+text)}
    c,err:=readDiscoveryConfig(filepath.Join(base,"config.json"),m.owner);if os.IsNotExist(err){return nil};if err!=nil{return err}
    if c.systemName!=name{return errors.New("system instance name mismatch")}
    transport,agent:=c.Transport,c.Agent
    if !identifier.MatchString(agent)||(transport!="subsystem"&&transport!="stdio"&&transport!="https"){return errors.New("invalid service configuration")}
    fmt.Fprintln(out,"Transport: "+transport)
    fmt.Fprintln(out,"Service user: "+inspectionString(&c.ServiceUser))
    fmt.Fprintln(out,"Agent: "+agent)
    mfa:="disabled";if c.MFA{mfa="enabled"};_,err=fmt.Fprintln(out,"MFA: "+mfa);return err
}
