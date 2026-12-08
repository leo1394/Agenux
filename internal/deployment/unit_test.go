package deployment

import (
    "bytes"
    "encoding/xml"
    "io"
    "os"
    "os/exec"
    "path/filepath"
    "runtime"
    "strings"
    "testing"
)
func TestUnitEscapesPathsWithoutShell(t *testing.T){
    unit:=Unit{"opencode-main","/Program Files/A&B/agenux","/state/$HOME%name/config.json","/state/service.log"}
    plist,err:=unit.Launchd();if err!=nil{t.Fatal(err)}
    decoder:=xml.NewDecoder(bytes.NewReader(plist));var values []string
    for{token,err:=decoder.Token();if err==io.EOF{break};if err!=nil{t.Fatal(err)};if element,ok:=token.(xml.StartElement);ok&&element.Name.Local=="string"{var value string;if err=decoder.DecodeElement(&value,&element);err!=nil{t.Fatal(err)};values=append(values,value)}}
    if !strings.Contains(strings.Join(values,"|"),unit.Binary+"|supervise|--config|"+unit.Config){t.Fatal("argument vector changed")}
    service,err:=unit.Systemd();if err!=nil{t.Fatal(err)}
    if !strings.Contains(string(service),`ExecStart="/Program Files/A&B/agenux" supervise --config "/state/$$HOME%%name/config.json"`){t.Fatal("unsafe systemd escaping")}
    if unit.Name()!="agenux-opencode-main.service"||unit.Label()!="dev.agenux.subsystem.opencode-main"{t.Fatal("wrong instance binding")}
}
func TestUnitRejectsInjectionAndNonCanonicalPaths(t *testing.T){
    for _,path:=range []string{"relative","/tmp/../other","/tmp/config\nExecStart=/evil","/tmp/config\x00"}{u:=Unit{"default","/bin/agenux",path,"/state/log"};if _,err:=u.Systemd();err==nil{t.Fatal("unsafe path accepted")}}
    for _,name:=range []string{"../other","discover","Upper"}{u:=Unit{name,"/bin/agenux","/state/config","/state/log"};if _,err:=u.Launchd();err==nil{t.Fatal("unsafe instance accepted")}}
}

func TestLaunchdArtifactPassesNativePlistValidation(t *testing.T){
    if runtime.GOOS!="darwin"{t.Skip("native launchd plist validation requires macOS")}
    data,err:=(Unit{"default","/usr/local/bin/agenux","/Library/Application Support/AgenuxSubsystem/config.json","/Library/Application Support/AgenuxSubsystem/service.log"}).Launchd();if err!=nil{t.Fatal(err)}
    path:=filepath.Join(t.TempDir(),"synthetic.plist");if err=os.WriteFile(path,data,0600);err!=nil{t.Fatal(err)}
    if err=exec.Command("/usr/bin/plutil","-lint",path).Run();err!=nil{t.Fatal("native plist validation failed",err)}
}
