package core

import (
    "bytes"
    "encoding/json"
    "regexp"
)

var pageID=regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)

// Normalize object order for retries, preserving list order and omitted fields.
// Decode exact keys once so no unreviewed fields reach the model.
func pageSnapshot(raw json.RawMessage)(string,error){
    if raw==nil{return "",nil}
    if len(raw)>8192||!json.Valid(raw){return "",ErrTextInput}
    dec:=json.NewDecoder(bytes.NewReader(raw))
    if tok,err:=dec.Token();err!=nil||tok!=json.Delim('{'){return "",ErrTextInput}
    fields:=map[string]any{}
    legacy,modern:=false,false
    for dec.More(){
        tok,err:=dec.Token()
        key,ok:=tok.(string)
        if err!=nil||!ok||fields[key]!=nil{return "",ErrTextInput}
        switch key{
        case "version":
            var version int
            if dec.Decode(&version)!=nil||version!=2{return "",ErrTextInput}
            fields[key]=version
            modern=true
        case "pane","environment","focusedService","section","page","focus":
            if key=="pane"||key=="focusedService"{legacy=true}
            if key=="page"||key=="focus"{modern=true}
            var id string
            if dec.Decode(&id)!=nil||!pageID.MatchString(id){return "",ErrTextInput}
            fields[key]=id
        case "selectedServices","logServices","selection","related":
            if key=="selection"||key=="related"{modern=true}else{legacy=true}
            var ids []string
            if dec.Decode(&ids)!=nil||ids==nil||len(ids)>32{return "",ErrTextInput}
            seen:=map[string]bool{}
            for _,id:=range ids{
                if seen[id]||!pageID.MatchString(id){return "",ErrTextInput}
                seen[id]=true
            }
            fields[key]=ids
        case "truncated":
            var flag *bool
            if dec.Decode(&flag)!=nil||flag==nil{return "",ErrTextInput}
            fields[key]=*flag
        default:return "",ErrTextInput
        }
    }
    if modern{
        if legacy||fields["version"]==nil||fields["page"]==nil{return "",ErrTextInput}
    }else if fields["pane"]==nil{return "",ErrTextInput}
    data,err:=json.Marshal(fields)
    return string(data),err
}
