package core

import (
    "agenux-cli/internal/identity"
    "encoding/json"
    "errors"
)

var errExclusive=errors.New("SESSION_OBSERVE_ONLY")

// Ownership uses the server-generated connection ID. Attachment IDs supplied
// by clients never grant ownership, even across connections of one principal.
func (s *Server) openExclusive(auth *identity.Connection,peer *terminalPeer,p map[string]json.RawMessage)(any,error){
    principal,err:=auth.Authorize();if err!=nil{return nil,err}
    r:=s.terminals;if r==nil{return nil,errUnsupported}
    r.mu.Lock();defer r.mu.Unlock()
    result,err:=s.dispatch(auth,"session.open",p);if err!=nil{return nil,err}
    key:=principal.ID+":"+result.(map[string]string)["sessionId"]
    if r.exclusive==nil{r.exclusive=map[string]string{}}
    r.exclusive[key]=peer.id
    return result,nil
}

// A disconnected owner leaves a running terminal protected through process
// exit. Once idle, the saved history can be resumed normally.
func (r *terminalRegistry) ownerDisconnected(id string){
    r.mu.Lock();defer r.mu.Unlock()
    for key,owner:=range r.exclusive{
        if owner!=id{continue}
        if job:=r.jobs[key];job!=nil&&!job.Snapshot().Finished{
            go func(key string,done <-chan struct{}){<-done;r.mu.Lock();delete(r.exclusive,key);r.mu.Unlock()}(key,job.Done())
        }else{delete(r.exclusive,key)}
    }
}

func (s *Server) checkSessionEdit(auth *identity.Connection,peer *terminalPeer,sid string)error{
    principal,err:=auth.Authorize();if err!=nil{return err}
    r:=s.terminals;if r==nil{return nil}
    r.mu.Lock();defer r.mu.Unlock()
    if owner:=r.exclusive[principal.ID+":"+sid];owner!=""&&owner!=peer.id{return errExclusive}
    return nil
}
