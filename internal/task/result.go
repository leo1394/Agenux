package task

import (
    "encoding/json"
    "unicode/utf8"
)

// Result parts are data from a fixed executor, not commands or fetch requests.
// Raw media and URLs remain inert; no network access is performed here.
func validResult(raw json.RawMessage,replyMode string)bool{
    if replyMode!=""&&replyMode!="message"{return false}
    if len(raw)==0||string(raw)=="null"{return replyMode==""}
    if len(raw)>262144{return false};var parts []map[string]json.RawMessage
    if json.Unmarshal(raw,&parts)!=nil||len(parts)==0||len(parts)>256{return false}
    for _,part:=range parts{
        count:=0;for _,key:=range []string{"text","data","raw","url"}{if value,ok:=part[key];ok{count++;if key!="data"{var s string;if string(value)=="null"||json.Unmarshal(value,&s)!=nil{return false}}}}
        if count!=1{return false}
    };return true
}

func ValidateResult(artifact string,parts json.RawMessage,replyMode string)error{
    if len(artifact)>262144||!utf8.ValidString(artifact)||!validResult(parts,replyMode){return ErrRequest};return nil
}
