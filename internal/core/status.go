package core

import (
    "agenux-cli/internal/identity"
    "strings"
    "time"
)

// These are observations, not a maintenance authorization. Native model work
// inside a PTY is opaque; zero attachments must never be reported as idle.
func (s *Server) activityStatus(p identity.Principal)(map[string]any,error){
    result:=map[string]any{"state":"running","scope":"principal","activeRpcTurns":0,"openTerminals":0,"terminalAttachments":0,"pendingClientTools":0,"nativeTaskActivity":"unknown","taskLedgerAvailable":s.tasks!=nil,"observedAt":time.Now().UTC().Format(time.RFC3339Nano)}
    if s.terminals!=nil{
        s.terminals.mu.Lock()
        for key:=range s.terminals.turns{if strings.HasPrefix(key,p.ID+":"){result["activeRpcTurns"]=result["activeRpcTurns"].(int)+1}}
        for key,job:=range s.terminals.jobs{
            if !strings.HasPrefix(key,p.ID+":"){continue}
            snapshot:=job.Snapshot();if snapshot.Finished{continue}
            result["openTerminals"]=result["openTerminals"].(int)+1
            result["terminalAttachments"]=result["terminalAttachments"].(int)+snapshot.Attachments
            result["pendingClientTools"]=result["pendingClientTools"].(int)+snapshot.PendingTools
        }
        s.terminals.mu.Unlock()
    }
    if s.tasks!=nil{
        counts,err:=s.tasks.Activity(p);if err!=nil{return nil,err}
        result["queuedTasks"]=counts.Queued;result["activeTasks"]=counts.Working
        result["authWaitingTasks"]=counts.Auth;result["inputWaitingTasks"]=counts.Input
    }
    return result,nil
}
