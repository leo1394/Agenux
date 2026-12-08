package core

import (
    "agenux-cli/internal/identity"
    "encoding/json"
    "errors"
)

var errArchiveParams=errors.New("INVALID_ARCHIVE_PARAMS")
func archiveParam(params map[string]json.RawMessage,fallback bool)(bool,error){
    raw:=params["archived"];if len(raw)==0{return fallback,nil}
    if string(raw)=="null"{return false,errArchiveParams}
    var value bool;if json.Unmarshal(raw,&value)!=nil{return false,errArchiveParams};return value,nil
}
func (s *Server) archiveSession(p identity.Principal,id string,archived bool)error{
    // Serialize with native launch and deletion. A detached live PTY is busy.
    if s.terminals!=nil{s.terminals.mu.Lock();defer s.terminals.mu.Unlock()}
    if _,err:=s.sessions.Find(p,id);err!=nil{return err}
    if s.terminals!=nil{if s.terminals.turns[p.ID+":"+id]!=nil{return errBusy};if job:=s.terminals.jobs[p.ID+":"+id];job!=nil&&!job.Snapshot().Finished{return errBusy}}
    return s.sessions.Archive(p,id,archived)
}
