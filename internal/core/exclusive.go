package core

import (
    "agenux-cli/internal/identity"
    "crypto/rand"
    "crypto/sha256"
    "crypto/subtle"
    "encoding/base64"
    "encoding/json"
    "errors"
)

var errExclusive=errors.New("SESSION_OBSERVE_ONLY")

func recoveryToken()(string,[32]byte,error){
    var secret [32]byte
    if _,err:=rand.Read(secret[:]);err!=nil{return "",[32]byte{},err}
    token:=base64.RawURLEncoding.EncodeToString(secret[:])
    return token,sha256.Sum256([]byte(token)),nil
}

func (s *Server) recoverExclusive(auth *identity.Connection,peer *terminalPeer,p map[string]json.RawMessage)(any,error){
    principal,err:=s.authorize(auth,identity.NativeAccess);if err!=nil{return nil,err}
    r:=s.terminals;if r==nil{return nil,errUnsupported}
    sid:=stringParam(p,"sessionId");token:=stringParam(p,"recoveryToken")
    if len(p)!=2||len(token)!=43{return nil,errExclusive}
    key:=principal.ID+":"+sid;digest:=sha256.Sum256([]byte(token))
    r.mu.Lock();defer r.mu.Unlock()
    saved,ok:=r.recovery[key]
    if !ok||!saved.disconnected||subtle.ConstantTimeCompare(saved.digest[:],digest[:])!=1{return nil,errExclusive}
    if r.activeDone(key)==nil{return nil,errExclusive}
    next,hash,err:=recoveryToken();if err!=nil{return nil,err}
    r.exclusive[key]=peer.id;r.recovery[key]=ownerRecovery{digest:hash}
    return map[string]string{"sessionId":sid,"recoveryToken":next},nil
}

type ownerRecovery struct{digest [32]byte;disconnected bool}

// Ownership uses the server-generated connection ID. Attachment IDs supplied
// by clients never grant ownership, even across connections of one principal.
func (s *Server) openExclusive(auth *identity.Connection,peer *terminalPeer,p map[string]json.RawMessage)(any,error){
    principal,err:=s.authorize(auth,identity.NativeAccess);if err!=nil{return nil,err}
    r:=s.terminals;if r==nil{return nil,errUnsupported}
    r.mu.Lock();defer r.mu.Unlock()
    token,hash,err:=recoveryToken();if err!=nil{return nil,err}
    result,err:=s.dispatch(auth,"session.open",p);if err!=nil{return nil,err}
    key:=principal.ID+":"+result.(map[string]string)["sessionId"]
    if r.exclusive==nil{r.exclusive=map[string]string{}}
    if r.recovery==nil{r.recovery=map[string]ownerRecovery{}}
    r.exclusive[key]=peer.id;r.recovery[key]=ownerRecovery{digest:hash}
    result.(map[string]string)["recoveryToken"]=token
    return result,nil
}

// The registry lock protects both a PTY and a detached structured turn.
func(r *terminalRegistry)activeDone(key string)<-chan struct{}{
    if turn:=r.turns[key];turn!=nil{return turn.done}
    if job:=r.jobs[key];job!=nil&&!job.Snapshot().Finished{return job.Done()}
    return nil
}

// Once idle, the saved history can be resumed normally.
func (r *terminalRegistry) ownerDisconnected(id string){
    r.mu.Lock();defer r.mu.Unlock()
    for key,owner:=range r.exclusive{
        if owner!=id{continue}
        if done:=r.activeDone(key);done!=nil{
            saved:=r.recovery[key];saved.disconnected=true;r.recovery[key]=saved
            go func(key string,done <-chan struct{}){<-done;r.mu.Lock();if r.exclusive[key]==id{delete(r.exclusive,key);delete(r.recovery,key)};r.mu.Unlock()}(key,done)
        }else{delete(r.exclusive,key);delete(r.recovery,key)}
    }
}

func (s *Server) checkSessionEdit(auth *identity.Connection,peer *terminalPeer,sid string)error{
    principal,err:=s.authorize(auth,identity.NativeAccess);if err!=nil{return err}
    r:=s.terminals;if r==nil{return nil}
    r.mu.Lock();defer r.mu.Unlock()
    if owner:=r.exclusive[principal.ID+":"+sid];owner!=""&&owner!=peer.id{return errExclusive}
    return nil
}
