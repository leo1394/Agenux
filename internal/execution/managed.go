//go:build darwin || linux

package execution

import (
    "agenux-cli/internal/terminal"
    "context"
    "errors"
    "io"

    "sync"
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
    peers map[string]chan terminal.Event
    done chan struct{}
}

func Manage(p ProcessPTY,catalog string)(*Managed,error){
    if p==nil{return nil,ErrPlan}
    cols,rows,err:=p.Size();if err!=nil{return nil,err}
    state,err:=terminal.New(catalog,cols,rows,0);if err!=nil{return nil,err}
    m:=&Managed{state:state,pty:p,peers:map[string]chan terminal.Event{},done:make(chan struct{})}
    go m.readOutput()
    return m,nil
}
// deliver runs only under mu. Queue overflow closes the slow attachment and
// releases its authority; other peers and the execution continue. The output
// pump uses 4KiB chunks, bounding each 256-entry peer queue to about 1.5MiB.
func (m *Managed) deliver(events []terminal.Event){
    for len(events)>0{
        event:=events[0];events=events[1:]
        queue:=m.peers[event.AttachmentID];if queue==nil{continue}
        select{case queue<-event:default:
            close(queue);delete(m.peers,event.AttachmentID)
            events=append(events,m.state.Detach(event.AttachmentID)...)
        }
    }
}
func (m *Managed) readOutput(){
    defer close(m.done)
    data:=make([]byte,4096)
    for{
        n,err:=m.pty.Read(data)
        if n>0{m.mu.Lock();events,outErr:=m.state.Output(data[:n]);m.deliver(events);m.mu.Unlock();if outErr!=nil{m.pty.Stop();break}}
        if err!=nil{if !errors.Is(err,io.EOF){m.pty.Stop()};break}
    }
    waitErr:=m.pty.Wait();code:=0;if waitErr!=nil{code=1;var status interface{ExitCode()int;error};if errors.As(waitErr,&status){code=status.ExitCode()}}
    m.mu.Lock();m.deliver(m.state.Exit(code,"process-exited"));for id,queue:=range m.peers{close(queue);delete(m.peers,id)};m.mu.Unlock()
    m.pty.Close()
}
func (m *Managed) Attach(id,catalog string,p terminal.OpenParams)(terminal.OpenResult,<-chan terminal.Event,error){
    m.mu.Lock();defer m.mu.Unlock()
    queue:=m.peers[id];created:=queue==nil
    if created{queue=make(chan terminal.Event,256);m.peers[id]=queue}
    result,events,err:=m.state.AttachPTY(id,catalog,p,m.pty)
    if err!=nil{if created{delete(m.peers,id);close(queue)};return result,nil,err}
    m.deliver(events)
    if m.peers[id]==nil{return result,queue,terminal.ErrLimit}
    return result,queue,nil
}
func (m *Managed) Detach(id string){m.mu.Lock();defer m.mu.Unlock();if q:=m.peers[id];q!=nil{close(q);delete(m.peers,id)};m.deliver(m.state.Detach(id))}
func (m *Managed) Acquire(id string,p terminal.ControlParams)(terminal.Summary,error){m.mu.Lock();defer m.mu.Unlock();s,events,err:=m.state.Acquire(id,p);m.deliver(events);return s,err}
func (m *Managed) Release(id string,p terminal.ControlParams)(terminal.Summary,error){m.mu.Lock();defer m.mu.Unlock();s,events,err:=m.state.Release(id,p);m.deliver(events);return s,err}
func (m *Managed) Input(id string,p terminal.ControlParams,data string)error{m.mu.Lock();defer m.mu.Unlock();return m.state.WriteInput(id,p,data,m.pty)}
func (m *Managed) Resize(id string,p terminal.ControlParams,cols,rows int)error{m.mu.Lock();defer m.mu.Unlock();events,err:=m.state.ResizePTY(id,p,cols,rows,m.pty);m.deliver(events);return err}
// Ready must only be called by a validated adapter run channel, never a client.
func (m *Managed) Ready(){m.mu.Lock();defer m.mu.Unlock();m.deliver(m.state.MarkReady())}
func (m *Managed) Snapshot()terminal.Snapshot{return m.state.Snapshot()}
func (m *Managed) Read(after uint64)(terminal.Replay,error){return m.state.Read(after)}
func (m *Managed) Done()<-chan struct{}{return m.done}
func (m *Managed) Shutdown(ctx context.Context)error{return m.pty.Shutdown(ctx)}

func (m *Managed) Attached(id string)bool{return m.state.Attached(id)}
