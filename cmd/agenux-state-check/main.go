// Offline, bounded compatibility validator. No network, execution or live store.
package main

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/task"
    "agenux-cli/internal/session"
    "bytes"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
)
type request struct{Version int;Instance string;Principals []string;Profiles []task.Profile;Ledger json.RawMessage;Catalog json.RawMessage;Bindings []bindingRequest}
type bindingRequest struct{Profile adapter.Profile;Principal,Session,Project,NativeID string;Existing json.RawMessage}
func run(input io.Reader,output io.Writer)error{
    data,err:=io.ReadAll(io.LimitReader(input,2097153));if err!=nil||len(data)>2097152{return errors.New("OFFLINE_INPUT_LIMIT")}
    var req request;decoder:=json.NewDecoder(bytes.NewReader(data));decoder.DisallowUnknownFields();if decoder.Decode(&req)!=nil||decoder.Decode(new(any))!=io.EOF||req.Version!=1||len(req.Bindings)>1000{return errors.New("OFFLINE_INPUT_INVALID")}
    if err=task.ValidateOfflineLedger(req.Ledger,req.Instance,req.Principals,req.Profiles);err!=nil{return errors.New("OFFLINE_LEDGER_INVALID")}
    if len(req.Catalog)>0{if session.ValidateOfflineCatalog(req.Catalog,req.Instance,req.Principals)!=nil{return errors.New("OFFLINE_CATALOG_INVALID")}}
    var catalog struct{Sessions []struct{ID string `json:"id"`;Principal string `json:"principalId"`;Project string `json:"projectId"`}}
    rows:=map[string]struct{Principal,Project string}{}
    if len(req.Catalog)>0{if json.Unmarshal(req.Catalog,&catalog)!=nil{return errors.New("OFFLINE_CATALOG_INVALID")};for _,row:=range catalog.Sessions{rows[row.ID]=struct{Principal,Project string}{row.Principal,row.Project}}}
    bindings:=map[string]json.RawMessage{};owners:=map[string]bool{};for _,p:=range req.Principals{owners[p]=true}
    for _,b:=range req.Bindings{
        if !owners[b.Principal]||bindings[b.Session]!=nil{return errors.New("OFFLINE_BINDING_INVALID")}
        if len(req.Catalog)>0{row,ok:=rows[b.Session];if !ok||row.Principal!=b.Principal||row.Project!=b.Project{return errors.New("OFFLINE_BINDING_CATALOG_MISMATCH")}}
        native:=b.NativeID;if len(b.Existing)>0{native,err=adapter.VerifyOfflineBinding(b.Profile,b.Existing,b.Principal,b.Session,b.Project);if err!=nil{return errors.New("OFFLINE_BINDING_INVALID")}}
        raw,e:=adapter.OfflineBinding(b.Profile,b.Principal,b.Session,b.Project,native);if e!=nil{return errors.New("OFFLINE_BINDING_INVALID")};bindings[b.Session]=raw
    }
    canonical,err:=task.CanonicalOfflineLedger(req.Ledger,req.Instance,req.Principals,req.Profiles);if err!=nil{return err}
    return json.NewEncoder(output).Encode(map[string]any{"version":1,"validated":true,"bindings":bindings,"ledger":canonical})
}
func main(){if len(os.Args)!=1{fmt.Fprintln(os.Stderr,"OFFLINE_ARGUMENTS_INVALID");os.Exit(1)};if err:=run(os.Stdin,os.Stdout);err!=nil{fmt.Fprintln(os.Stderr,err);os.Exit(1)}}
