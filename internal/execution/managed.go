//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/terminal"
    "context"
    "errors"
    "io"

    "sync"
    "sync/atomic"
)

// Managed serializes state transitions and event delivery around a trusted PTY.
// It is not an authorization boundary: a future core registry must bind every
// operation to its authenticated principal/session before calling this object.
// It never treats transport detach as process cancellation.
type ProcessPTY interface {
    Read([]byte)(int,error)
    Write([]byte)(int,error)
    Resize(int,int)error
    Size()(int,int,error)
    Wait()error
    Done()<-chan struct{}
    Close()error
    Stop()error
    Shutdown(context.Context)error
}
type Managed struct {
    mu sync.Mutex
    state *terminal.Session
    pty ProcessPTY
    peers map[string]*EventStream
    done chan struct{}
}

func Manage(p ProcessPTY,catalog string)(*Managed,error){
    if p==nil{return nil,ErrPlan}
    cols,rows,err:=p.Size();if err!=nil{return nil,err}
    state,err:=terminal.New(catalog,cols,rows,0);if err!=nil{return nil,err}
    state.EnableViewport()
    m:=&Managed{state:state,pty:p,peers:map[string]*EventStream{},done:make(chan struct{})}
    go m.readOutput()
    return m,nil
}
// EventStream has one reader. Attach snapshots the bounded history under mu;
// only events produced after that snapshot compete for live queue capacity.
type EventStream struct{
    latest atomic.Uint64
    initial []terminal.Event
    live chan terminal.Event
    detached chan struct{}
}
func (q *EventStream) Next(ctx context.Context)(terminal.Event,bool){
    select{case <-ctx.Done():return terminal.Event{},false;case <-q.detached:return terminal.Event{},false;default:}
    if len(q.initial)>0{
        event:=q.initial[0];q.initial[0]=terminal.Event{};q.initial=q.initial[1:]
        if len(q.initial)==0{q.initial=nil}
        return event,true
    }
    select{case <-ctx.Done():return terminal.Event{},false;case <-q.detached:return terminal.Event{},false;case event,ok:=<-q.live:if event.Kind=="changed"{event.LastSeq=q.latest.Swap(0)};return event,ok}
}
// deliver runs only under mu. Queue overflow closes the slow attachment and
// releases its authority; other peers and the execution continue. The output
// pump uses 4KiB chunks, bounding each 256-entry peer queue to about 1.5MiB.
func (m *Managed) deliver(events []terminal.Event){
    for len(events)>0{
        event:=events[0];events=events[1:]
        queue:=m.peers[event.AttachmentID];if queue==nil{continue}
        // One pending invalidation covers any number of newer frames.
        if event.Kind=="changed"&&queue.latest.Swap(event.LastSeq)!=0{continue}
        select{case queue.live<-event:default:
            close(queue.detached);delete(m.peers,event.AttachmentID)
            events=append(events,m.state.Detach(event.AttachmentID)...)
        }
    }
}
func (m *Managed) readOutput(){
    defer close(m.done)
    data:=make([]byte,4096)
    for{
        n,err:=m.pty.Read(data)
        if n>0{m.mu.Lock();events,outErr:=m.state.Output(data[:n]);m.state.FlushReplies(m.pty);m.deliver(events);m.mu.Unlock();if outErr!=nil{m.pty.Stop();break}}
        if err!=nil{if !errors.Is(err,io.EOF){m.pty.Stop()};break}
    }
    waitErr:=m.pty.Wait();code:=0;if waitErr!=nil{code=1;var status interface{ExitCode()int;error};if errors.As(waitErr,&status){code=status.ExitCode()}}
    m.mu.Lock();m.deliver(m.state.Exit(code,"process-exited"));for id,queue:=range m.peers{close(queue.live);delete(m.peers,id)};m.mu.Unlock()
    m.pty.Close()
}
func (m *Managed) Attach(id,catalog string,p terminal.OpenParams)(terminal.OpenResult,*EventStream,error){
    m.mu.Lock();defer m.mu.Unlock()
    result,events,err:=m.state.AttachPTY(id,catalog,p,m.pty)
    if err!=nil{return result,nil,err}
    if queue:=m.peers[id];queue!=nil{return result,queue,nil}
    queue:=&EventStream{initial:events[:0],live:make(chan terminal.Event,256),detached:make(chan struct{})}
    // Only the joining peer gets a snapshot. Control and resize broadcasts
    // for existing peers still pass through the slow-consumer check.
    for _,event:=range events{
        if event.AttachmentID==id{queue.initial=append(queue.initial,event)}else{m.deliver([]terminal.Event{event})}
    }
    m.peers[id]=queue
    return result,queue,nil
}
func (m *Managed) Detach(id string){m.mu.Lock();defer m.mu.Unlock();if q:=m.peers[id];q!=nil{close(q.detached);delete(m.peers,id)};m.deliver(m.state.Detach(id))}
func (m *Managed) Acquire(id string,p terminal.ControlParams)(terminal.Summary,error){m.mu.Lock();defer m.mu.Unlock();s,events,err:=m.state.Acquire(id,p);m.deliver(events);return s,err}
func (m *Managed) Release(id string,p terminal.ControlParams)(terminal.Summary,error){m.mu.Lock();defer m.mu.Unlock();s,events,err:=m.state.Release(id,p);m.deliver(events);return s,err}
func (m *Managed) Input(id string,p terminal.ControlParams,data string)error{m.mu.Lock();defer m.mu.Unlock();return m.state.WriteInput(id,p,data,m.pty)}
func (m *Managed) Resize(id string,p terminal.ControlParams,cols,rows int)error{m.mu.Lock();defer m.mu.Unlock();events,err:=m.state.ResizePTY(id,p,cols,rows,m.pty);m.deliver(events);return err}
// Ready must only be called by a validated adapter run channel, never a client.
func (m *Managed) Ready(){m.mu.Lock();defer m.mu.Unlock();m.deliver(m.state.MarkReady())}
func (m *Managed) Snapshot()terminal.Snapshot{return m.state.Snapshot()}
func (m *Managed) Screen(id,run string,after *uint64)(terminal.Screen,error){return m.state.Screen(id,run,after)}
func (m *Managed) Scrollback(id,run string,before *uint64,limit int)(terminal.History,error){return m.state.Scrollback(id,run,before,limit)}
func (m *Managed) Read(after uint64)(terminal.Replay,error){return m.state.Read(after)}
func (m *Managed) Done()<-chan struct{}{return m.done}
func (m *Managed) Shutdown(ctx context.Context)error{return m.pty.Shutdown(ctx)}

func (m *Managed) Attached(id string)bool{return m.state.Attached(id)}
