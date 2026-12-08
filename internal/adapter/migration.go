package adapter

import (
    "agenux-cli/internal/identity"
    "encoding/json"
)
// OfflineBinding never creates a native session. Existing IDs are required for
// OpenCode; a missing/uncertain binding cannot silently allocate a replacement.
func OfflineBinding(p Profile,principal,sid,project,native string)(json.RawMessage,error){
    if !identity.ValidPrincipalID(principal)||!identity.ValidPrincipalID(sid)||project!=""&&!identity.ValidPrincipalID(project){return nil,ErrBinding}
    hash,err:=ProfileFingerprint(p);if err!=nil{return nil,err}
    if p.Type=="pi"&&native!="pi.jsonl"||p.Type=="opencode"&&!nativeID.MatchString(native){return nil,ErrNative}
    return json.Marshal(binding{Version:1,Principal:principal,Session:sid,ProjectID:project,Profile:hash,Type:p.Type,State:"ready",NativeID:native})
}
func VerifyOfflineBinding(p Profile,data json.RawMessage,principal,sid,project string)(string,error){
    var b binding;if json.Unmarshal(data,&b)!=nil{return "",ErrBinding}
    expected,err:=OfflineBinding(p,principal,sid,project,b.NativeID);if err!=nil{return "",err}
    var a,bv map[string]any;if json.Unmarshal(expected,&a)!=nil||json.Unmarshal(data,&bv)!=nil||len(a)!=len(bv){return "",ErrBinding}
    for key,value:=range a{if bv[key]!=value{return "",ErrBinding}};return b.NativeID,nil
}
