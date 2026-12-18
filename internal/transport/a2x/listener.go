package a2x

import (
    "context"
    "errors"
    "net"
    "sync"
)

const MaxConnections=128
var ErrCapacity=errors.New("candidate connection limit reached")
var ErrDuplicate=errors.New("connection already admitted")

// Connections owns the peer lifetime. The service stops admission before
// waiting for handlers so they can still finish business-layer cleanup.
type Connections struct{
    Limit int // optional lower deployment limit, fixed before the first Accept
    mu sync.Mutex
    active map[*net.UnixConn]bool
    wg sync.WaitGroup
    closed bool
}

func(c *Connections)Count()int{c.mu.Lock();defer c.mu.Unlock();return len(c.active)}
func(c *Connections)Accept(peer *net.UnixConn)(func(),error){
    c.mu.Lock();defer c.mu.Unlock()
    if c.closed{peer.Close();return nil,net.ErrClosed}
    if c.active[peer]{return nil,ErrDuplicate}
    if len(c.active)>=MaxConnections||c.Limit>0&&len(c.active)>=c.Limit{peer.Close();return nil,ErrCapacity}
    if c.active==nil{c.active=map[*net.UnixConn]bool{}}
    c.active[peer]=true
    c.wg.Add(1)
    return func(){peer.Close();c.mu.Lock();delete(c.active,peer);c.mu.Unlock();c.wg.Done()},nil
}
func(c *Connections)Close(){
    c.mu.Lock();defer c.mu.Unlock()
    c.closed=true
    for peer:=range c.active{peer.Close()}
}
func(c *Connections)Wait(){c.wg.Wait()}

// Bound goroutine creation even before authentication. Connections.Accept also
// covers callers serving individual connections on the same service.
func Listen(ctx context.Context,listener *net.UnixListener,serve func(context.Context,*net.UnixConn)error)error{
    ctx,cancel:=context.WithCancel(ctx)
    var peers sync.WaitGroup
    defer func(){cancel();listener.Close();peers.Wait()}()
    done:=make(chan struct{});defer close(done)
    go func(){select{case <-ctx.Done():listener.Close();case <-done:}}()
    slots:=make(chan struct{},MaxConnections)
    for{
        peer,err:=listener.AcceptUnix();if err!=nil{if ctx.Err()!=nil{return nil};return err}
        select{case slots<-struct{}{}:peers.Add(1);go func(){defer peers.Done();defer func(){<-slots}();_=serve(ctx,peer)}();default:peer.Close()}
    }
}
