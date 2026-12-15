package task

import (
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/identity"
    "encoding/json"
)

func statusEvents(t Task)[]Event{if len(t.StatusEvents)>0{return t.StatusEvents};return t.Events}
// ValidateOfflineLedger uses the same decoder as the live ledger, but opens no
// store, starts no worker, and cannot replay queued work. Migration permits only
// settled tasks: pending work requires an explicit disposition before export.
func ValidateOfflineLedger(data []byte,instance string,principals []string,profiles []Profile)error{
    if len(data)>1048576||!identity.ValidPrincipalID(instance)||len(profiles)>64{return ErrState}
    owners:=map[string]bool{};for _,id:=range principals{if !identity.ValidPrincipalID(id)||owners[id]{return ErrState};owners[id]=true}
    l:=&Ledger{instance:instance,profiles:map[string]bool{},native:map[string]bool{},media:map[string]map[string]bool{}}
    for _,p:=range profiles{if !profileID.MatchString(p.Name)||l.profiles[p.Name]{return ErrState};if p.Native&&(p.RequireInput||len(p.InputMedia)>0){return ErrState};l.native[p.Name]=p.Native;l.profiles[p.Name]=true;l.media[p.Name]=map[string]bool{};for _,kind:=range p.InputMedia{if !attachment.TaskMedia(kind){return ErrState};l.media[p.Name][kind]=true}}
    d,err:=l.decode(data);if err!=nil{return err}
    for _,g:=range d.Grants{if !owners[g.Principal]{return ErrState}}
    for _,t:=range d.Tasks{if t.State!="completed"&&t.State!="failed"&&t.State!="canceled"{return ErrState}}
    return nil
}

// CanonicalOfflineLedger emits the exact runtime wire representation, including
// default fields. Startup serialization must not look like a data mutation.
func CanonicalOfflineLedger(data []byte,instance string,principals []string,profiles []Profile)(json.RawMessage,error){
    if err:=ValidateOfflineLedger(data,instance,principals,profiles);err!=nil{return nil,err}
    var d document;if err:=json.Unmarshal(data,&d);err!=nil{return nil,err};return json.Marshal(d)
}
