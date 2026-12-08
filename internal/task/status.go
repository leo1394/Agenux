package task

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/store"
)

// Count the full ledger, not List's most recent 100 entries. No task text,
// credentials or artifacts are needed to report principal-scoped activity.
type Activity struct{Queued,Working,Auth,Input int}
func (l *Ledger) Activity(p identity.Principal)(Activity,error){
    result:=Activity{}
    if !validOwner(p){return result,ErrUnavailable}
    err:=l.state.Update(func(tx *store.Tx)error{
        d,err:=l.load(tx);if err!=nil{return err}
        for _,t:=range d.Tasks{if t.Principal!=p.ID{continue};switch t.State{
        case "queued":result.Queued++
        case "working":result.Working++
        case "auth":result.Auth++
        case "input":result.Input++
        }};return nil
    });return result,err
}
