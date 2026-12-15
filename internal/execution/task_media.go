package execution

import (
    "agenux-cli/internal/multimedia"
    "agenux-cli/internal/platform"
    "bytes"
    "context"
    "os/exec"
    "path/filepath"
    "syscall"
    "time"
)

func(p FixedTaskProfile)PDFInfo()string{return filepath.Join(filepath.Dir(p.PDFExecutable),"pdfinfo")}

// The same conversion policy runs under the fixed task account. No model
// credentials, proxy settings or application attachment directory are passed.
func(p FixedTaskProfile)converter(credential *syscall.Credential)multimedia.Run{
    return func(ctx context.Context,name string,args []string,data []byte,limit int)([]byte,error){
        if p.PDFExecutable==""||credential==nil||credential.Uid==0{return nil,ErrIsolation}
        var path string
        switch name{
        case "pdfinfo":path=p.PDFInfo()
        case "pdftotext":path=p.PDFExecutable
        default:return nil,ErrIsolation
        }
        if platform.RootPath(path,false)!=nil{return nil,ErrIsolation}
        work,cancel:=context.WithCancel(ctx);defer cancel()
        output:=&taskOutput{limit:limit,cancel:cancel}
        command:=exec.CommandContext(work,path,args...)
        command.Env=[]string{"LC_ALL=C","PATH=/usr/bin:/bin"}
        command.Dir=p.Directory
        command.SysProcAttr=&syscall.SysProcAttr{Credential:credential}
        command.WaitDelay=time.Second
        command.Stdin=bytes.NewReader(data);command.Stdout=taskWriter{output,true}
        if err:=command.Run();err!=nil||output.overflow{return nil,multimedia.ErrConversion}
        return output.stdout.Bytes(),nil
    }
}
