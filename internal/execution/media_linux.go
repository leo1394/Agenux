package execution

import (
    "agenux-cli/internal/multimedia"
    "agenux-cli/internal/platform"
    "bytes"
    "context"
    "fmt"
    "io"
    "os"
    "os/exec"
    "path/filepath"
    "regexp"
    "time"
)

var ocrLanguage=regexp.MustCompile("^[A-Za-z0-9_]+([+][A-Za-z0-9_]+)*$")

func mediaProgram(name string)string{
    if name=="whisper-cli"{return "/usr/local/bin/whisper-cli"}
    return filepath.Join("/usr/bin",name)
}

func(rt TextRuntime)checkMedia()error{
    programs:=rt.InputModes.Programs()
    if len(programs)==0{return nil}
    if os.Geteuid()==0{return ErrIsolation}
    for _,name:=range append(programs,"bwrap","prlimit"){
        path:=mediaProgram(name)
        st,err:=os.Stat(path)
        if err!=nil||platform.RootPath(path,false)!=nil||st.Mode()&0111==0{return fmt.Errorf("trusted media executable required: %s",path)}
        if name=="whisper-cli"&&platform.RootPath(rt.WhisperModel,false)!=nil{return fmt.Errorf("trusted WhisperModel required")}
        if name=="tesseract"&&rt.OCRLanguage!=""&&(!ocrLanguage.MatchString(rt.OCRLanguage)||len(rt.OCRLanguage)>64){return ErrIsolation}
    }
    return nil
}

// No network, host home, credential file, attachment directory or user-supplied
// path is mounted. The only input from the application is a bounded stdin pipe.
func(rt TextRuntime)convertMedia(ctx context.Context,name string,args []string,data []byte,limit int)([]byte,error){
    path:=mediaProgram(name)
    if platform.RootPath(path,false)!=nil{return nil,ErrIsolation}
    mounts:=[]string{"--unshare-all","--die-with-parent","--new-session","--clearenv","--cap-drop","ALL",
        "--ro-bind","/usr/lib","/usr/lib","--ro-bind-try","/usr/lib64","/usr/lib64","--symlink","usr/lib","/lib","--symlink","usr/lib64","/lib64",
        "--ro-bind","/usr/bin/prlimit","/limit","--ro-bind",path,"/convert","--proc","/proc","--dev","/dev",
        "--tmpfs","/tmp","--chdir","/tmp","--setenv","HOME","/tmp","--setenv","LC_ALL","C","--setenv","OMP_THREAD_LIMIT","2"}
    switch name{
    case "whisper-cli":
        if platform.RootPath(rt.WhisperModel,false)!=nil{return nil,ErrIsolation}
        mounts=append(mounts,"--ro-bind",rt.WhisperModel,"/model.bin","--ro-bind-try","/usr/local/lib","/usr/local/lib","--setenv","LD_LIBRARY_PATH","/usr/local/lib")
    case "pdfinfo","pdftotext","pdftoppm","tesseract":
        for _,dir:=range []string{"/usr/share/poppler","/usr/share/tesseract-ocr","/usr/share/tessdata","/usr/share/fonts","/etc/fonts"}{
            mounts=append(mounts,"--ro-bind-try",dir,dir)
        }
        if name=="tesseract"&&rt.OCRLanguage!=""{args[len(args)-1]=rt.OCRLanguage}
    default:return nil,ErrIsolation
    }
    mounts=append(mounts,"--","/limit","--as=4294967296","--cpu=90","--fsize=8388608","--nofile=128","--core=0","--","/convert")
    work,cancel:=context.WithCancel(ctx);defer cancel()
    cmd:=exec.CommandContext(work,"/usr/bin/bwrap",append(mounts,args...)...)
    cmd.Env=[]string{"PATH=/usr/bin:/bin"}
    cmd.Stdin=bytes.NewReader(data)
    cmd.WaitDelay=time.Second
    stdout,err:=cmd.StdoutPipe();if err!=nil{return nil,err}
    if err=cmd.Start();err!=nil{return nil,err}
    out,err:=io.ReadAll(io.LimitReader(stdout,int64(limit+1)))
    if err!=nil||len(out)>limit{cancel()}
    if wait:=cmd.Wait();wait!=nil||err!=nil||len(out)>limit||ctx.Err()!=nil{return nil,multimedia.ErrConversion}
    return out,nil
}
