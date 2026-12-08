package main

import (
    "bytes"
    "os"
    "path/filepath"
    "strings"
    "testing"
)
func TestMFAStatusOnlyReportsValidatedMetadata(t *testing.T){
    c:=syntheticNativeContext(t,"pi");c.config.MFA=true
    var out bytes.Buffer
    if err:=mfaStatusFor(c,&out);err!=nil||out.String()!="Registered: false\nEnabled: true\n"{t.Fatal(err,out.String())}
    os.Mkdir(c.home,0700);key:=filepath.Join(c.home,"mfa.key")
    // Public synthetic bytes, never a real enrollment key.
    os.WriteFile(key,[]byte(strings.Repeat("x",20)),0400);out.Reset()
    if err:=mfaStatusFor(c,&out);err!=nil||out.String()!="Registered: true\nEnabled: true\n"{t.Fatal(err,out.String())}
    os.Rename(key,key+".saved");os.Symlink(key+".saved",key)
    if err:=mfaStatusFor(c,&out);err==nil{t.Fatal("accepted key symlink")}
    os.Remove(key);os.Link(key+".saved",key)
    if err:=mfaStatusFor(c,&out);err==nil{t.Fatal("accepted linked key")}
}
