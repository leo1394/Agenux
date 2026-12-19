package main

import (
    "os"
    "os/exec"
    "path/filepath"
    "runtime"
    "strings"
    "testing"
)

func TestUpgradeStableRelease(t *testing.T){
    for _,v:=range []struct{old,next string;upgrade bool}{
        {"1.0.0","1.0.1",true},{"1.9.9","1.10.0",true},{"1.0.1","1.0.1",false},{"2.0.0","1.99.99",false},
    }{
        if newerCLI(v.old,v.next)!=v.upgrade{t.Fatal(v)}
    }
    if stableTag.MatchString("https://github.com/leo1394/Agenux/releases/tag/v1.0.1-rc1")||
        !stableTag.MatchString("https://github.com/leo1394/Agenux/releases/tag/v1.0.1"){t.Fatal("invalid release detection")}
}

func TestUpgradeUserInstallation(t *testing.T){
    if runtime.GOOS!="linux"||os.Geteuid()==0{t.Skip("unprivileged Linux installation")}
    prefix:=t.TempDir()
    root:=filepath.Join(prefix,"lib","agenux")
    release:=filepath.Join(root,"1.0.0-"+strings.Repeat("a",64))
    bin:=filepath.Join(release,"bin","agenux")
    if err:=os.MkdirAll(filepath.Dir(bin),0700);err!=nil{t.Fatal(err)}
    if err:=os.WriteFile(bin,nil,0700);err!=nil{t.Fatal(err)}
    if err:=os.Symlink(release,filepath.Join(root,"current"));err!=nil{t.Fatal(err)}
    if err:=os.WriteFile(filepath.Join(release,"install.sh"),[]byte(`[[ "$1" == --prefix && "$2" == "$TEST_PREFIX" && $EUID != 0 ]] && touch "$2/upgraded"`),0600);err!=nil{t.Fatal(err)}
    t.Setenv("TEST_PREFIX",prefix)
    if err:=upgradeCLI(bin,nil);err!=nil{t.Fatal(err)}
    if _,err:=os.Stat(filepath.Join(prefix,"upgraded"));err!=nil{t.Fatal(err)}
}

func TestManagedUpgradeTransaction(t *testing.T){
    if _,err:=exec.LookPath("python3");err!=nil{t.Skip("requires Python 3")}
    c:=exec.Command("python3","-I","-S","testdata/upgrade_managed_test.py")
    c.Stdin=strings.NewReader(managedUpgrade)
    if out,err:=c.CombinedOutput();err!=nil{t.Fatalf("%v: %s",err,out)}
}
