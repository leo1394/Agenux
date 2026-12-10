package main

import (
    "os"
    "path/filepath"
    "testing"
)

func TestManagedUpgradeHonorsAgentPinOnly(t *testing.T){
    p:=filepath.Join(t.TempDir(),"requirements.txt")
    if err:=os.WriteFile(p,[]byte("[agent]\npi-agent==1.9.0\n[skills]\n./private-skill\n[plugins]\nhttps://example.invalid/plugin\n"),0600);err!=nil{t.Fatal(err)}
    if v,err:=requestedPiVersion(p,"");err!=nil||v!="1.9.0"{t.Fatal(v,err)}
    if _,err:=requestedPiVersion(p,"1.8.0");err==nil{t.Fatal("explicit version overrode deployment pin")}
}
