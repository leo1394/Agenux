package agentruntime

import (
    "archive/tar"
    "context"
    "crypto/sha256"
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "os/user"
    "path/filepath"
    "strconv"
    "strings"
    "syscall"
    "time"
)

type sandbox struct{dir string;cred *syscall.Credential}
func newSandbox()(sandbox,error){
    var s sandbox
    nobody,err:=user.Lookup("nobody");if err!=nil{return s,err}
    parse:=func(v string)(uint32,error){n,e:=strconv.ParseInt(v,10,64);if e!=nil||n==0||n < -2 || n>4294967294{return 0,ErrIsolation};return uint32(n),nil}
    uid,err:=parse(nobody.Uid);if err!=nil{return s,err};gid,err:=parse(nobody.Gid);if err!=nil{return s,err}
    // A root user's TMPDIR is commonly private and inaccessible after dropping UID.
    dir,err:=os.MkdirTemp("/tmp","agenux-stage-");if err!=nil{return s,err}
    if err=os.Chown(dir,int(uid),int(gid));err!=nil{os.Remove(dir);return s,err}
    return sandbox{dir,&syscall.Credential{Uid:uid,Gid:gid,Groups:[]uint32{}}},nil
}
func(s sandbox) command(ctx context.Context,path string,args ...string)*exec.Cmd{
    c:=exec.CommandContext(ctx,path,args...);c.Dir=s.dir;c.Env=[]string{"HOME="+s.dir,"PATH=/usr/bin:/bin","TMPDIR="+s.dir,"BUN_INSTALL_CACHE_DIR="+filepath.Join(s.dir,"cache")}
    c.SysProcAttr=&syscall.SysProcAttr{Credential:s.cred,Setpgid:true};c.Cancel=func()error{return syscall.Kill(-c.Process.Pid,syscall.SIGKILL)};c.WaitDelay=time.Second
    return c
}

func(s sandbox) dependencyArchive(ctx context.Context)*exec.Cmd{
    cmd:=s.command(ctx,"/usr/bin/tar","-cf","-","node_modules")
    // Darwin tar otherwise emits AppleDouble entries even beside the archive root.
    cmd.Env=append(cmd.Env,"COPYFILE_DISABLE=1")
    return cmd
}

// Unprivileged tar reads the installer-owned tree. Root materializes only new
// files and directories; links are created last so no write can traverse them.
func extractDependencies(input io.Reader,root string)error{return extractTree(input,root,false)}
func extractTree(input io.Reader,root string,bundle bool)error{
    tr:=tar.NewReader(input);links:=map[string]string{}
    var total int64
    for count:=0;;count++{
        h,err:=tr.Next();if err==io.EOF{break};if err!=nil{return err}
        rel:=strings.TrimSuffix(h.Name,"/")
        if bundle{
            rel=strings.TrimPrefix(rel,"./")
            if rel=="."&&h.Typeflag==tar.TypeDir{continue}
            if !filepath.IsLocal(rel)||filepath.Clean(rel)!=rel||h.Typeflag==tar.TypeLink{return ErrIsolation}
            rel="node_modules/"+rel
        }
        if count>=100000{return errors.New("runtime dependency archive entry limit")}
        if !filepath.IsLocal(rel)||filepath.Clean(rel)!=rel||(rel!="node_modules"&&!strings.HasPrefix(rel,"node_modules/")){return fmt.Errorf("invalid dependency archive path: %.256q",h.Name)}
        path:=filepath.Join(root,rel)
        switch h.Typeflag{
        case tar.TypeDir:
            if err=os.Mkdir(path,0755);err!=nil{return err}
            if err=os.Chmod(path,0755);err!=nil{return err}
        case tar.TypeReg,tar.TypeRegA,tar.TypeLink:
            var source io.Reader=tr;size:=h.Size;mode:=os.FileMode(0644)
            var original *os.File
            if h.Typeflag==tar.TypeLink{
                if !filepath.IsLocal(h.Linkname)||!strings.HasPrefix(filepath.Clean(h.Linkname),"node_modules/"){return ErrIsolation}
                original,err=os.Open(filepath.Join(root,h.Linkname));if err!=nil{return err}
                st,e:=original.Stat();if e!=nil||!st.Mode().IsRegular(){original.Close();return ErrIsolation}
                source=original;size=st.Size()
            }
            total+=size
            if size<0||size>MaxRuntimeBinarySize||!bundle&&size>256<<20||total>1<<30{if original!=nil{original.Close()};return errors.New("runtime dependency size limit")}
            if h.Mode&0111!=0{mode=0755}
            f,e:=os.OpenFile(path,os.O_CREATE|os.O_EXCL|os.O_WRONLY,mode)
            if e==nil{_,e=io.CopyN(f,source,size);if e==nil{e=f.Chmod(mode)};if e==nil{e=f.Sync()};ce:=f.Close();if e==nil{e=ce}}
            if original!=nil{original.Close()};if e!=nil{return e}
        case tar.TypeSymlink:
            if filepath.IsAbs(h.Linkname)||!filepath.IsLocal(filepath.Join(filepath.Dir(rel),h.Linkname)){return ErrIsolation}
            if _,ok:=links[path];ok{return ErrIsolation};links[path]=h.Linkname
        default:return errors.New("unsupported runtime dependency archive entry")
        }
    }
    for path:=range links{
        // No archive-created link may become the parent of a later write.
        st,err:=os.Stat(filepath.Dir(path));if err!=nil||!st.IsDir(){return ErrIsolation}
    }
    for path,target:=range links{if err:=os.Symlink(target,path);err!=nil{return err}}
    for path:=range links{
        real,err:=filepath.EvalSymlinks(path);if err!=nil||!strings.HasPrefix(real,root+string(os.PathSeparator)){return ErrIsolation}
    }
    return nil
}
func treeDigest(root string)(string,error){
    sum:=sha256.New()
    err:=filepath.Walk(filepath.Join(root,"node_modules"),func(path string,info os.FileInfo,err error)error{
        if err!=nil{return err};rel,err:=filepath.Rel(root,path);if err!=nil{return err}
        fmt.Fprintf(sum,"%q %o ",rel,info.Mode())
        switch{
        case info.IsDir():
        case info.Mode()&os.ModeSymlink!=0:
            target,e:=os.Readlink(path);if e!=nil{return e};fmt.Fprintf(sum,"%q",target)
        case info.Mode().IsRegular():
            f,e:=os.Open(path);if e!=nil{return e};content:=sha256.New();_,e=io.Copy(content,f);f.Close();if e!=nil{return e};fmt.Fprintf(sum,"%x",content.Sum(nil))
        default:return ErrIsolation
        }
        io.WriteString(sum,"\n");return nil
    })
    return fmt.Sprintf("%x",sum.Sum(nil)),err
}
func verifyRuntimeTree(root string)error{
    actual,err:=treeDigest(root);if err!=nil{return err}
    pin,err:=os.ReadFile(filepath.Join(root,"tree.sha256"));if err!=nil{return err}
    if string(pin)!=actual{return errors.New("runtime dependency checksum mismatch")};return nil
}
