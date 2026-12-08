//go:build darwin

package execution

import (
    "context"
    "os/exec"
    "strings"
    "time"
)

// Darwin POSIX mode bits do not describe ACL grants. Reject any extended ACL
// rather than guessing its effective rights. Use the fixed system utility with
// no shell, a bounded deadline and a fixed locale; never log its output.
func noExtendedACL(path string)bool{
    ctx,cancel:=context.WithTimeout(context.Background(),2*time.Second);defer cancel()
    command:=exec.CommandContext(ctx,"/bin/ls","-lde",path);command.Env=[]string{"LC_ALL=C","PATH=/usr/bin:/bin"}
    data,err:=command.Output();if err!=nil{return false}
    fields:=strings.Fields(string(data));return len(fields)>0&&!strings.Contains(fields[0],"+")
}
