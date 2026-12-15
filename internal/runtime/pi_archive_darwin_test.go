package agentruntime

import (
    "bytes"
    "context"
    "os"
    "os/exec"
    "path/filepath"
    "testing"
)

func TestPiArchiveOmitsDarwinMetadata(t *testing.T){
    sandbox:=sandbox{dir:t.TempDir()}
    dir:=filepath.Join(sandbox.dir,"node_modules")
    if err:=os.Mkdir(dir,0755);err!=nil{t.Fatal(err)}
    if out,err:=exec.Command("/usr/bin/xattr","-w","com.apple.FinderInfo","12345678901234567890123456789012",dir).CombinedOutput();err!=nil{t.Fatalf("xattr: %s: %v",out,err)}
    data,err:=sandbox.dependencyArchive(context.Background()).Output();if err!=nil{t.Fatal(err)}
    if err=extractDependencies(bytes.NewReader(data),t.TempDir());err!=nil{t.Fatal(err)}
}
