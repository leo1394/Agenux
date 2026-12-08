//go:build darwin || linux

package execution

import (
    "os"
    "os/exec"
    "path/filepath"
    "strings"
    "testing"
)
func TestNativeHistoryWorkerProcess(t *testing.T){
    if os.Getenv("AGENUX_HISTORY_WORKER_TEST")=="1"{if RunHistoryWorker(os.Getenv("AGENUX_HISTORY_DIRECTORY"),"last",os.Stdout)!=nil{os.Exit(3)};os.Exit(0)}
    if os.Geteuid()==0{t.Skip("reader must be unprivileged")}
    directory:=t.TempDir();if os.Chmod(directory,0700)!=nil{t.Fatal("chmod")};journal:=filepath.Join(directory,"pi.jsonl")
    run:=func()([]byte,error){command:=exec.Command(os.Args[0],"-test.run=^TestNativeHistoryWorkerProcess$");command.Env=append(os.Environ(),"AGENUX_HISTORY_WORKER_TEST=1","AGENUX_HISTORY_DIRECTORY="+directory);return command.CombinedOutput()}
    if out,err:=run();err!=nil||!strings.Contains(string(out),`"messages":[]`){t.Fatal("missing journal",err)}
    if os.WriteFile(journal,[]byte(`{"id":"a","type":"message","message":{"role":"user","content":"fixture"}}`),0600)!=nil{t.Fatal("write")}
    if out,err:=run();err!=nil||!strings.Contains(string(out),`"text":"fixture"`){t.Fatal("journal",err)}
    if os.Chmod(journal,0666)!=nil{t.Fatal("chmod")};if _,err:=run();err==nil{t.Fatal("writable journal")}
    if os.Remove(journal)!=nil||os.Symlink(filepath.Join(directory,"absent"),journal)!=nil{t.Fatal("symlink")};if _,err:=run();err==nil{t.Fatal("symlink journal")}
}
