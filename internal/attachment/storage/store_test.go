package storage

import (
    "agenux-cli/internal/attachment"
    "os"
    "path/filepath"
    "strings"
    "testing"
)

func TestBindingRecoveryAndExpiry(t *testing.T){
    root:=t.TempDir()
    s,err:=Open(root);if err!=nil{t.Fatal(err)}
    scope:=Scope{"alice",strings.Repeat("a",32)}
    data:=[]byte("private input")
    put:=func(key string,data []byte)(attachment.Metadata,error){return s.Put(scope,key,"text/plain",attachment.Digest(data),data)}
    first,err:=put("test",data);if err!=nil{t.Fatal(err)}
    if _,err=put("test",[]byte("changed"));err!=attachment.ErrConflict{t.Fatal("idempotency",err)}
    s,err=Open(root);if err!=nil{t.Fatal(err)}
    if next,e:=put("test",data);e!=nil||next!=first{t.Fatal("restart",e)}
    for _,other:=range []Scope{{"bob",scope.Session},{"alice",strings.Repeat("b",32)}}{
        if _,err=s.Get(other,first.ID);err!=attachment.ErrMissing||len(s.List(other))!=0||s.Delete(other,first.ID)!=attachment.ErrMissing{t.Fatal("cross-scope access")}
    }
    file,err:=s.Get(scope,first.ID);if err!=nil||string(file.Data)!=string(data){t.Fatal("input",err)}
    path:=filepath.Join(s.dir,first.ID)
    f,err:=os.OpenFile(path,os.O_WRONLY,0);if err!=nil{t.Fatal(err)}
    offset,err:=f.Seek(-1,2);if err!=nil||offset==0{t.Fatal(err)}
    if _,err=f.Write([]byte("!"));err!=nil{t.Fatal(err)}
    f.Close()
    if _,err=s.Get(scope,first.ID);err==nil{t.Fatal("corrupt file")}
    if err=s.Sweep(first.Expires);err!=nil{t.Fatal(err)}
    if _,err=os.Lstat(path);!os.IsNotExist(err){t.Fatal("expired file retained")}
    if _,err=s.Get(scope,"../other");err!=attachment.ErrMissing{t.Fatal(err)}
}
