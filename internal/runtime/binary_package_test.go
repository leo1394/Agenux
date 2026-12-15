package agentruntime

import (
    "archive/tar"
    "bytes"
    "compress/gzip"
    "crypto/sha512"
    "encoding/base64"
    "os"
    "path/filepath"
    "testing"

    "agenux-cli/internal/adapter"
)

func TestBinaryCompanion(t *testing.T){
    def:=adapter.Lookup("codex")
    _,_,member:=def.BinaryPackage("linux","x64")
    helper:=filepath.Join(filepath.Dir(member),"codex-code-mode-host")
    for _,test:=range []struct{name string;members []string;valid bool}{
        {"before",[]string{helper,member},true},
        {"after",[]string{member,helper},true},
        {"missing",[]string{member},false},
        {"wrong-directory",[]string{member,"package/codex-code-mode-host"},false},
        {"other-files",[]string{"package/../../unexpected",member,helper},true},
    }{
        t.Run(test.name,func(t *testing.T){
            var data bytes.Buffer
            gz:=gzip.NewWriter(&data)
            tw:=tar.NewWriter(gz)
            for _,name:=range test.members{
                if err:=tw.WriteHeader(&tar.Header{Name:name,Size:int64(len(name)),Mode:0755});err!=nil{t.Fatal(err)}
                if _,err:=tw.Write([]byte(name));err!=nil{t.Fatal(err)}
            }
            if err:=tw.Close();err!=nil{t.Fatal(err)}
            if err:=gz.Close();err!=nil{t.Fatal(err)}
            sum:=sha512.Sum512(data.Bytes())
            meta:=binaryRelease{Member:member,Companion:def.Companion}
            meta.Dist.Integrity="sha512-"+base64.StdEncoding.EncodeToString(sum[:])
            root:=t.TempDir()
            err:=unpackBinary(&data,meta,filepath.Join(root,"codex"))
            if (err==nil)!=test.valid{t.Fatal("unexpected archive result",err)}
            if !test.valid{return}
            files,err:=os.ReadDir(root)
            if err!=nil||len(files)!=2{t.Fatal("unexpected files",err)}
            for _,name:=range []string{member,helper}{
                raw,err:=os.ReadFile(filepath.Join(root,filepath.Base(name)))
                if err!=nil||string(raw)!=name{t.Fatal("wrong binary",name,err)}
            }
        })
    }
}
