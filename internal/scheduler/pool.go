// Package scheduler arbitrates physical execution only. The caller commits
// admission first and retains the authorization and the durable task reference.
package scheduler

import (
    "context"
    "sync"
    "time"
    "agenux-cli/internal/consumerstats"
)

type Class struct{
    Keys [3]string
    Concurrent [3]int
    Cost,TenantWeight int
}

type request struct{
    Class
    resume bool
    since time.Time
    ready chan struct{}
    finish func(*consumerstats.Meter)
}

// A level owns one rotation per parent. Deficits belong to backlogged
// partitions, never to an individual session or to an idle tenant.
type level struct{
    order []string
    children map[string]*level
    deficit,quantum int
    queue []*request
    resumes int
}

func(l *level)add(r *request,depth int){
    if depth==3{l.queue=append(l.queue,r);return}
    if l.children==nil{l.children=map[string]*level{}}
    key:=r.Keys[depth]
    if l.children[key]==nil{
        quantum:=1
        if depth==0{quantum=max(1,min(8,r.TenantWeight))}
        l.children[key]=&level{quantum:quantum}
        l.order=append(l.order,key)
    }
    l.children[key].add(r,depth+1)
}

func(l *level)remove(r *request,depth int){
    if depth==3{
        for i,item:=range l.queue{
            if item==r{l.queue=append(l.queue[:i],l.queue[i+1:]...);return}
        }
        return
    }
    key:=r.Keys[depth]
    child:=l.children[key]
    child.remove(r,depth+1)
    if len(child.order)+len(child.queue)==0{
        delete(l.children,key)
        for i,k:=range l.order{
            if k==key{l.order=append(l.order[:i],l.order[i+1:]...);break}
        }
    }
}

func(l *level)next(depth int,active map[string]int,now time.Time)*request{
    if depth==3{
        var first,resume *request
        for _,r:=range l.queue{
            if r.resume&&resume==nil{resume=r}
            if !r.resume&&first==nil{first=r}
        }
        r:=first
        if first==nil||resume!=nil&&l.resumes<2&&now.Sub(first.since)<10*time.Second{r=resume}
        cost:=r.Cost
        if now.Sub(r.since)>=30*time.Second{cost=1}
        for i,k:=range r.Keys{if n:=r.Concurrent[i];n>0&&active[k]>=n{return nil}}
        if r.resume{l.resumes++}else{l.resumes=0}
        r.Cost=cost
        return r
    }
    for range len(l.order){
        k:=l.order[0]
        c:=l.children[k]
        // Charge the chosen leaf to every ancestor after selection. Passing
        // a parent's remaining credit down would let cheap siblings consume
        // it every rotation and permanently starve a more expensive leaf.
        if c.deficit<=0{c.deficit+=c.quantum}
        var chosen *request
        if c.deficit>0{
            chosen=c.next(depth+1,active,now)
            if chosen!=nil{c.deficit-=chosen.Cost}
        }
        if len(l.order)>1&&(chosen==nil||c.deficit<=0){l.order=append(l.order[1:],k)}
        if chosen!=nil{return chosen}
    }
    return nil
}

type Pool struct{
    mu sync.Mutex
    tree level
    active map[string]int
    free int
    window window
}

func New(slots int,b Budget)*Pool{return &Pool{free:b.Slots(slots),active:map[string]int{},window:window{Budget:b}}}

func(p *Pool)FreeSlots()int{
    p.mu.Lock();defer p.mu.Unlock()
    return p.free
}

func(p *Pool)dispatch(){
    now:=time.Now()
    for p.free>0&&len(p.tree.order)>0&&p.available(now){
        var r *request
        // Three nested rotations may each owe seven quanta after the same
        // expensive step. Repay all three before declaring the queue blocked.
        for range 1+3*7{
            r=p.tree.next(0,p.active,now)
            if r!=nil{break}
        }
        if r==nil{return}
        p.tree.remove(r,0)
        r.finish=p.takeLocked(r.Class)
        close(r.ready)
    }
}

func(p *Pool)Acquire(ctx context.Context,c Class,resume bool,meter *consumerstats.Meter)(func(),error){
    if err:=ctx.Err();err!=nil{return nil,err}
    c.Cost=max(1,min(c.Cost,8))
    r:=&request{Class:c,resume:resume,since:time.Now(),ready:make(chan struct{})}
    consumerstats.Queued.Add(1)
    defer func(){consumerstats.Queued.Add(-1);consumerstats.QueueTime.Observe(time.Since(r.since))}()
    p.mu.Lock()
    p.tree.add(r,0)
    p.dispatch()
    p.mu.Unlock()
    select{
    case <-r.ready:
    case <-ctx.Done():
        p.mu.Lock()
        select{
        case <-r.ready:p.mu.Unlock()
        default:p.tree.remove(r,0);p.dispatch();p.mu.Unlock();return nil,ctx.Err()
        }
    }
    if meter==nil{meter=&consumerstats.Meter{}}
    release:=func(){r.finish(meter)}
    if ctx.Err()!=nil{release();return nil,ctx.Err()}
    return release,nil
}

// ReserveTurn applies the same physical, partition and model ceilings without
// enqueueing. A nil meter rolls back an unused reservation (e.g. failed commit).
func(p *Pool)ReserveTurn(c Class)func(*consumerstats.Meter){
    p.mu.Lock();defer p.mu.Unlock()
    if p.free==0||len(p.tree.order)>0||!p.available(time.Now()){return nil}
    for i,k:=range c.Keys{
        if n:=c.Concurrent[i];n>0&&p.active[k]>=n{return nil}
    }
    return p.takeLocked(c)
}

func(p *Pool)takeLocked(c Class)func(*consumerstats.Meter){
    held:=p.window.reserve()
    p.free--
    for _,k:=range c.Keys{p.active[k]++}
    start:=time.Now()
    consumerstats.Executing.Add(1)
    var once sync.Once
    return func(meter *consumerstats.Meter){
        once.Do(func(){
            consumerstats.ExecutionTime.Observe(time.Since(start))
            consumerstats.Executing.Add(-1)
            p.mu.Lock();defer p.mu.Unlock()
            if meter==nil{delete(p.window.held,held)}else{held.settle(meter)}
            p.free++
            for _,k:=range c.Keys{
                p.active[k]--
                if p.active[k]==0{delete(p.active,k)}
            }
            p.dispatch()
        })
    }
}
