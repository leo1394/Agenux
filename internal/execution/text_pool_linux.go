package execution

import (
    "agenux-cli/internal/consumerstats"
    "context"
    "io"
    "net"
    "os"
    "os/exec"
    "time"
)

// One pool per broker, never shared across deployments. Only the trusted
// bootstrap is running. No CLI, request handler, tools or user data yet.
type workerPool struct{
    ctx context.Context
    cancel context.CancelFunc
    done chan struct{}
    idle chan *blankWorker
    demand chan TextRuntime
}

type blankWorker struct{
    entry,auth os.FileInfo
    model,path string
    born time.Time
    cmd *exec.Cmd
    cancel context.CancelFunc
    socket *net.UnixListener
    ready net.Conn
    out io.ReadCloser
    root string
}

const idleLifetime=30*time.Second

func newWorkerPool(rt TextRuntime)*workerPool{
    ctx,cancel:=context.WithCancel(context.Background())
    p:=&workerPool{ctx:ctx,cancel:cancel,done:make(chan struct{}),idle:make(chan *blankWorker,rt.WarmWorkers),demand:make(chan TextRuntime,1)}
    go p.manage(rt)
    return p
}

func(p *workerPool)close(){p.cancel();<-p.done}

func(p *workerPool)manage(rt TextRuntime){
    defer close(p.done)
    expire:=time.NewTimer(idleLifetime)
    defer expire.Stop()
    drain:=func(){
        for{
            select{
            case w:=<-p.idle:consumerstats.WarmIdle.Add(-1);w.discard()
            default:return
            }
        }
    }
    defer drain()
    // One initial spare. Grow by at most one extra per demand signal.
    target:=1
    for{
        if p.ctx.Err()!=nil{return}
        if len(p.idle)<target{
            w,err:=prepareWorker(p.ctx,rt)
            if err!=nil{
                consumerstats.WarmFailures.Add(1)
                target=0
            }else{
                consumerstats.WarmIdle.Add(1)
                p.idle<-w
            }
            continue
        }
        select{
        case <-p.ctx.Done():return
        case next:=<-p.demand:
            if next.entry!=rt.entry||next.Model!=rt.Model{drain();target=0}
            rt=next
            target=min(cap(p.idle),target+1)
            expire.Reset(idleLifetime)
        case <-expire.C:drain();target=0
        }
    }
}

// The demand channel receives only immutable deployment identifiers. A hot
// upgrade or a rotated service credential invalidates the old mount.
func(p *workerPool)take(rt TextRuntime)*blankWorker{
    next:=TextRuntime{entry:rt.entry,Model:rt.Model,CodexAuthFile:rt.CodexAuthFile,instanceID:rt.instanceID}
    defer func(){select{case p.demand<-next:default:}}()
    for{
        select{
        case w:=<-p.idle:
            consumerstats.WarmIdle.Add(-1)
            if w.valid(rt){
                w.ready.SetWriteDeadline(time.Now().Add(time.Second))
                _,err:=w.ready.Write([]byte{1})
                w.ready.Close()
                if err==nil{consumerstats.WarmHits.Add(1);return w}
            }
            w.discard()
        default:consumerstats.WarmMisses.Add(1);return nil
        }
    }
}

func(w *blankWorker)valid(rt TextRuntime)bool{
    if w.path!=rt.entry||w.model!=rt.Model||time.Since(w.born)>=idleLifetime{return false}
    entry,e:=os.Lstat(rt.entry)
    auth,a:=os.Lstat(rt.CodexAuthFile)
    return e==nil&&a==nil&&os.SameFile(entry,w.entry)&&os.SameFile(auth,w.auth)
}

func(w *blankWorker)discard(){
    w.cancel()
    if w.ready!=nil{w.ready.Close()}
    w.socket.Close()
    w.out.Close()
    w.cmd.Wait()
    os.RemoveAll(w.root)
}

func prepareWorker(ctx context.Context,rt TextRuntime)(*blankWorker,error){
    if err:=rt.validateCodex();err!=nil{return nil,err}
    entry,err:=os.Lstat(rt.entry);if err!=nil{return nil,err}
    auth,err:=os.Lstat(rt.CodexAuthFile);if err!=nil{return nil,err}
    w,err:=launchWorker(ctx,rt,true);if err!=nil{return nil,err}
    w.entry,w.auth=entry,auth
    deadline:=time.Now().Add(4*time.Second)
    w.socket.SetDeadline(deadline)
    w.ready,err=w.socket.Accept()
    if err==nil{
        var mark [1]byte
        w.ready.SetReadDeadline(deadline)
        _,err=io.ReadFull(w.ready,mark[:])
        if mark[0]!=1||!w.valid(rt){err=ErrIsolation}
    }
    if err!=nil{w.discard();return nil,err}
    w.socket.SetDeadline(time.Time{})
    return w,nil
}

// The instance credential stays on its existing read-only mount. Only
// launch the CLI after assignment. Never return a consumed worker to idle.
func awaitAssignment()error{
    for _,path:=range []string{"/work","/tmp","/home","/home/.codex"}{
        items,err:=os.ReadDir(path)
        if err!=nil{return ErrIsolation}
        switch path{
        case "/home":
            if len(items)!=1||items[0].Name()!=".codex"{return ErrIsolation}
        case "/home/.codex":
            if len(items)!=1||items[0].Name()!="auth.json"{return ErrIsolation}
        default:if len(items)!=0{return ErrIsolation}
        }
    }
    c,err:=net.DialTimeout("unix","/api.sock",time.Second)
    if err!=nil{return err}
    defer c.Close()
    c.SetDeadline(time.Now().Add(idleLifetime+5*time.Second))
    if _,err=c.Write([]byte{1});err!=nil{return err}
    var mark [1]byte
    if _,err=io.ReadFull(c,mark[:]);err!=nil||mark[0]!=1{return ErrIsolation}
    return nil
}
