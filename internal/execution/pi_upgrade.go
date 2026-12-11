package execution

import (
    "archive/tar"
    "bufio"
    "context"
    "crypto/sha256"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net/http"
    "os"
    "os/exec"
    "os/user"
    "path/filepath"
    "strconv"
    "strings"
    "syscall"
    "time"
)

func ResolvePiVersion(ctx context.Context, requested string)(string,error){
    if requested!="" && requested!="latest" && !piVersion.MatchString(requested){return "",errors.New("expected stable Pi version X.Y.Z")}
    if requested==""{requested="latest"}
    req,err:=http.NewRequestWithContext(ctx,"GET","https://registry.npmjs.org/@earendil-works%2fpi-coding-agent/"+requested,nil)
    if err!=nil{return "",err}
    client:=http.Client{Timeout:20*time.Second}
    resp,err:=client.Do(req);if err!=nil{return "",err};defer resp.Body.Close()
    var pkg struct{Name,Version string}
    if resp.StatusCode!=200||json.NewDecoder(io.LimitReader(resp.Body,4<<20)).Decode(&pkg)!=nil||pkg.Name!=piPackage||!piVersion.MatchString(pkg.Version)||(requested!="latest"&&requested!=pkg.Version){return "",errors.New("cannot resolve requested Pi release")}
    return pkg.Version,nil
}

type piSandbox struct{dir string;cred *syscall.Credential}
func newPiSandbox()(piSandbox,error){
    var s piSandbox
    nobody,err:=user.Lookup("nobody");if err!=nil{return s,err}
    parse:=func(v string)(uint32,error){n,e:=strconv.ParseInt(v,10,64);if e!=nil||n==0||n < -2 || n>4294967294{return 0,ErrIsolation};return uint32(n),nil}
    uid,err:=parse(nobody.Uid);if err!=nil{return s,err};gid,err:=parse(nobody.Gid);if err!=nil{return s,err}
    // A root user's TMPDIR is commonly private and inaccessible after dropping UID.
    dir,err:=os.MkdirTemp("/tmp","agenux-pi-");if err!=nil{return s,err}
    if err=os.Chown(dir,int(uid),int(gid));err!=nil{os.Remove(dir);return s,err}
    return piSandbox{dir,&syscall.Credential{Uid:uid,Gid:gid,Groups:[]uint32{}}},nil
}
func(s piSandbox) command(ctx context.Context,path string,args ...string)*exec.Cmd{
    c:=exec.CommandContext(ctx,path,args...);c.Dir=s.dir;c.Env=[]string{"HOME="+s.dir,"PATH=/usr/bin:/bin","TMPDIR="+s.dir,"BUN_INSTALL_CACHE_DIR="+filepath.Join(s.dir,"cache"),"PI_CODING_AGENT_DIR="+filepath.Join(s.dir,"pi-config"),"PI_SKIP_VERSION_CHECK=1"}
    c.SysProcAttr=&syscall.SysProcAttr{Credential:s.cred,Setpgid:true};c.Cancel=func()error{return syscall.Kill(-c.Process.Pid,syscall.SIGKILL)};c.WaitDelay=time.Second
    return c
}

func(s piSandbox) dependencyArchive(ctx context.Context)*exec.Cmd{
    cmd:=s.command(ctx,"/usr/bin/tar","-cf","-","node_modules")
    // Darwin tar otherwise emits AppleDouble entries even beside the archive root.
    cmd.Env=append(cmd.Env,"COPYFILE_DISABLE=1")
    return cmd
}

// Unprivileged tar reads the installer-owned tree. Root materializes only new
// files and directories; links are created last so no write can traverse them.
func extractPiTree(input io.Reader,root string)error{
    tr:=tar.NewReader(input);links:=map[string]string{}
    var total int64
    for count:=0;;count++{
        h,err:=tr.Next();if err==io.EOF{break};if err!=nil{return err}
        rel:=strings.TrimSuffix(h.Name,"/")
        if count>=100000{return errors.New("Pi dependency archive entry limit")}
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
            if size<0||size>256<<20||total>1<<30{if original!=nil{original.Close()};return errors.New("Pi dependency size limit")}
            if h.Mode&0111!=0{mode=0755}
            f,e:=os.OpenFile(path,os.O_CREATE|os.O_EXCL|os.O_WRONLY,mode)
            if e==nil{_,e=io.CopyN(f,source,size);if e==nil{e=f.Chmod(mode)};if e==nil{e=f.Sync()};ce:=f.Close();if e==nil{e=ce}}
            if original!=nil{original.Close()};if e!=nil{return e}
        case tar.TypeSymlink:
            if filepath.IsAbs(h.Linkname)||!filepath.IsLocal(filepath.Join(filepath.Dir(rel),h.Linkname)){return ErrIsolation}
            if _,ok:=links[path];ok{return ErrIsolation};links[path]=h.Linkname
        default:return errors.New("unsupported Pi dependency archive entry")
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
func piTreeDigest(root string)(string,error){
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
func verifyPiTree(root string)error{
    actual,err:=piTreeDigest(root);if err!=nil{return err}
    pin,err:=os.ReadFile(filepath.Join(root,"tree.sha256"));if err!=nil{return err}
    if string(pin)!=actual{return errors.New("Pi dependency checksum mismatch")};return nil
}
func(r RuntimeRevisions) probe(ctx context.Context,s piSandbox,entry,version string)error{
    output,err:=s.command(ctx,r.native.Executable,entry,"--version").Output()
    if err!=nil||strings.TrimSpace(string(output))!=version{return errors.New("staged Pi failed its version check")}
    // Read a disposable existing JSONL without opening a real user's history.
    history:=filepath.Join(s.dir,"history.jsonl")
    header:=map[string]any{"type":"session","version":3,"id":"1faa01d1-4153-47ae-8eeb-a3f79c04cb96","timestamp":"2025-01-01T00:00:00.000Z","cwd":s.dir}
    encoded,err:=json.Marshal(header);if err!=nil{return err}
    create:=s.command(ctx,"/bin/sh","-c","umask 077; cat > history.jsonl")
    create.Stdin=strings.NewReader(string(encoded)+"\n")
    if err=create.Run();err!=nil{return err}
    probe,cancel:=context.WithTimeout(ctx,20*time.Second);defer cancel()
    cmd:=s.command(probe,r.native.Executable,entry,"--mode","rpc","--no-extensions","--no-skills","-e",r.native.Bridge,"--session",history)
    stdin,err:=cmd.StdinPipe();if err!=nil{return err};defer stdin.Close()
    stdout,err:=cmd.StdoutPipe();if err!=nil{return err}
    if err=cmd.Start();err!=nil{return err};defer func(){cancel();cmd.Wait()}()
    if _,err=io.WriteString(stdin,"{\"id\":\"probe\",\"type\":\"get_state\"}\n");err!=nil{return err}
    scanner:=bufio.NewScanner(io.LimitReader(stdout,2<<20));scanner.Buffer(make([]byte,4096),1<<20)
    for scanner.Scan(){var result struct{ID,Type string;Success bool;Data struct{SessionID string}}
        if json.Unmarshal(scanner.Bytes(),&result)==nil&&result.ID=="probe"&&result.Type=="response"&&result.Success&&result.Data.SessionID==header["id"]{return nil}}
    return errors.New("staged Pi failed the RPC session compatibility check")
}
func(r RuntimeRevisions) Upgrade(ctx context.Context,version string,check bool)error{
    if !piVersion.MatchString(version){return errors.New("expected resolved Pi version")}
    lock,err:=r.changeLock();if err!=nil{return err};defer lock.Close()
    selection,err:=r.selection();if err!=nil{return err}
    active:=r.version(selection.Active)
    if active==version && !check{return nil}
    if !piVersion.MatchString(active)||strings.SplitN(active,".",2)[0]!=strings.SplitN(version,".",2)[0]{return errors.New("Pi major version change or unknown baseline: schedule an offline migration")}

    sandbox,err:=newPiSandbox();if err!=nil{return err};defer os.RemoveAll(sandbox.dir)
    if active == version {
        if selection.Active != deployedPi {
            if err := verifyPiTree(filepath.Join(r.root, version)); err != nil { return err }
        }
        return r.probe(ctx, sandbox, r.entry(selection.Active), version)
    }
    dest:=filepath.Join(r.root,version)
    if _,err=os.Lstat(dest);os.IsNotExist(err){
        cmd:=sandbox.command(ctx,r.native.Executable,"add","--ignore-scripts","--registry","https://registry.npmjs.org",piPackage+"@"+version)
        if err=cmd.Run();err!=nil{return fmt.Errorf("install Pi %s as nobody: %w",version,err)}
        stage,err:=os.MkdirTemp(r.root,".stage-");if err!=nil{return err};defer os.RemoveAll(stage)
        tarCmd:=sandbox.dependencyArchive(ctx);pipe,err:=tarCmd.StdoutPipe();if err!=nil{return err}
        if err=tarCmd.Start();err!=nil{return err};err=extractPiTree(pipe,stage);pipe.Close();waitErr:=tarCmd.Wait();if err!=nil{return err};if waitErr!=nil{return waitErr}
        if err=os.Chmod(stage,0755);err!=nil{return err}
        digest,err:=piTreeDigest(stage);if err!=nil{return err};if err=atomicRuntimeFile(filepath.Join(stage,"tree.sha256"),[]byte(digest));err!=nil{return err}
        if err=r.probe(ctx,sandbox,filepath.Join(stage,piCLI),version);err!=nil{return err}
        if check{return nil}
        if err=os.Rename(stage,dest);err!=nil{return err}
    }else if err!=nil{return err}else{
        if err=verifyPiTree(dest);err!=nil{return err}
        if err=r.probe(ctx,sandbox,r.entry(version),version);err!=nil{return err}
    }
    if check{return nil};return r.activate(selection.Active,version)
}
