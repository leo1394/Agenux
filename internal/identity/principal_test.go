package identity

import (
    "encoding/json"
    "os"
    "os/user"
    "path/filepath"
    "strings"
    "testing"
)

func TestMappingRejectsUnsafeFilesystemAndAmbiguousIdentity(t *testing.T) {
    account,err:=user.Current();if err!=nil{t.Fatal(err)}
    principal:=Principal{UID:uint32(os.Getuid()),Username:account.Username,ID:"12345678-1234-4234-8234-123456789abc"}
    good,_:=json.Marshal(map[string]any{"principals":[]Principal{principal}})
    for _,name:=range []string{"valid","symlink","public-file","public-directory","trailing-json","unknown-field","duplicate-uid","duplicate-id","invalid-id","oversize"}{
        t.Run(name,func(t *testing.T){
            dir:=t.TempDir();if err:=os.Chmod(dir,0700);err!=nil{t.Fatal(err)}
            file:=filepath.Join(dir,"principals.json");data:=good
            switch name {
            case "trailing-json":data=append(append([]byte{},good...),[]byte(" {}")...)
            case "unknown-field":data=[]byte(`{"principals":[],"unexpected":true}`)
            case "duplicate-uid","duplicate-id":
                other:=principal
                if name=="duplicate-uid"{other.ID="12345678-1234-4234-8234-123456789abd"}else{other.UID++}
                data,_=json.Marshal(map[string]any{"principals":[]Principal{principal,other}})
            case "invalid-id":data=[]byte(strings.Replace(string(good),principal.ID,"../foreign",1))
            case "oversize":data=[]byte(strings.Repeat(" ",65537))
            }
            if err:=os.WriteFile(file,data,0600);err!=nil{t.Fatal(err)}
            switch name {
            case "symlink":if err:=os.Rename(file,file+".real");err!=nil{t.Fatal(err)};if err:=os.Symlink(file+".real",file);err!=nil{t.Fatal(err)}
            case "public-file":if err:=os.Chmod(file,0644);err!=nil{t.Fatal(err)}
            case "public-directory":if err:=os.Chmod(dir,0755);err!=nil{t.Fatal(err)}
            }
            rows,err:=ReadPrincipals(file)
            if name=="valid"{if err!=nil||rows[principal.UID]!=principal{t.Fatalf("valid mapping rejected: %v",err)}}else if err==nil{t.Fatal("unsafe mapping accepted")}
        })
    }
}
