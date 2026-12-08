package execution

import (
    "os"
    "os/exec"
    "path/filepath"
    "syscall"
    "testing"
)
func TestExecutionParentUnderPrivateUmask(t *testing.T){
    if os.Getenv("AGENUX_PARENT_MODE_FIXTURE")=="1"{
        previous:=syscall.Umask(0077);defer syscall.Umask(previous)
        path:=filepath.Join(t.TempDir(),"principal");if err:=createTraversableParent(path);err!=nil{t.Fatal(err)}
        st,err:=os.Stat(path);if err!=nil{t.Fatal(err)};if st.Mode().Perm()!=0711{t.Fatalf("got %o want 711",st.Mode().Perm())}
        if err=os.Chmod(path,0700);err!=nil{t.Fatal(err)};if err=createTraversableParent(path);err!=nil{t.Fatal(err)};st,_=os.Stat(path);if st.Mode().Perm()!=0700{t.Fatal("changed preexisting directory")};return
    }
    command:=exec.Command(os.Args[0],"-test.run=^TestExecutionParentUnderPrivateUmask$");command.Env=append(os.Environ(),"AGENUX_PARENT_MODE_FIXTURE=1")
    if output,err:=command.CombinedOutput();err!=nil{t.Fatalf("parent mode regression: %v\n%s",err,output)}
}
