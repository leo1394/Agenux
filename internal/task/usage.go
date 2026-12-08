package task

import (
    "bytes"
    "encoding/json"
)
func validUsage(raw json.RawMessage)bool{
    if len(raw)==0||bytes.Equal(bytes.TrimSpace(raw),[]byte("null")){return true};if len(raw)>16384{return false}
    var object map[string]json.RawMessage;return json.Unmarshal(raw,&object)==nil&&object!=nil
}
// Usage snapshots replace previous values; they are not additive counters.
// The attempt fence prevents delayed provider callbacks changing another run.
func (l *Ledger) RecordUsage(id,attempt string,raw json.RawMessage)error{
    if len(raw)==0||bytes.Equal(bytes.TrimSpace(raw),[]byte("null"))||!validUsage(raw){return ErrRequest}
    var canonical bytes.Buffer;if json.Compact(&canonical,raw)!=nil{return ErrRequest}
    return l.change(func(d *document)error{
        for i:=range d.Tasks{t:=&d.Tasks[i];if t.ID!=id{continue};if t.AttemptID!=attempt||t.State!="working"{return ErrUnavailable}
            for _,g:=range d.Grants{if g.ID==t.GrantID&&(g.Revoked||g.Expires<=l.now().UnixMilli()){return ErrDenied}}
            if bytes.Equal(t.Usage,canonical.Bytes()){return nil}
            t.Usage=append(json.RawMessage(nil),canonical.Bytes()...);return l.event(d,t,"working","")
        };return ErrUnavailable
    })
}
