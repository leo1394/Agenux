// Package session stores candidate-only metadata; it does not start Agents.
package session

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/store"
    "bytes"
    "io"
    "unicode/utf16"
    "golang.org/x/text/unicode/norm"
    "encoding/json"
    "errors"
    "os"
    "strings"
    "unicode"
    "unicode/utf8"
)

var ErrNotFound=errors.New("SESSION_NOT_FOUND")
var ErrInvalidName=errors.New("Invalid session name")
var ErrState=errors.New("Invalid candidate session state")
var ErrArchived=errors.New("Workspace archived")
var ErrLimit=errors.New("Session limit reached")

type Record struct {
    ID string `json:"id"`
    PrincipalID string `json:"principalId"`
    Name string `json:"name"`
    ProjectID string `json:"projectId,omitempty"`
    Archived bool `json:"archived,omitempty"`
    Deleted bool `json:"deleted,omitempty"`
}
type document struct {
    Version int `json:"version"`
    InstanceID string `json:"instanceId"`
    Sessions []Record `json:"sessions"`
    Projects []Project `json:"projects,omitempty"`
}
type Repository struct{state *store.Store;instanceID string}
func(r *Repository)InstanceID()string{return r.instanceID}
func New(state *store.Store,instanceID string)(*Repository,error){
    if state==nil||!identity.ValidPrincipalID(instanceID){return nil,ErrState}
    r:=&Repository{state:state,instanceID:instanceID}
    err:=state.Update(func(tx *store.Tx)error{_,err:=r.load(tx);return err});return r,err
}
func (r *Repository) load(tx *store.Tx)(document,error){
    data,err:=tx.Read("go-sessions.json",1048576,0600)
    if os.IsNotExist(err){return document{Version:3,InstanceID:r.instanceID,Sessions:[]Record{}},nil}
    if err!=nil{return document{},ErrState}
    return r.decode(data)
}
func (r *Repository) decode(data []byte)(document,error){
    var d document
    decoder:=json.NewDecoder(bytes.NewReader(data));decoder.DisallowUnknownFields()
    if decoder.Decode(&d)!=nil||decoder.Decode(new(any))!=io.EOF||(d.Version!=1&&d.Version!=2&&d.Version!=3)||d.InstanceID!=r.instanceID||len(d.Sessions)>1000{return d,ErrState}
    ids:=map[string]bool{}
    for _,row:=range d.Sessions{
        if !identity.ValidPrincipalID(row.ID)||!identity.ValidPrincipalID(row.PrincipalID)||ids[row.ID]||!validName(row.Name)||d.Version==1&&row.Archived{return d,ErrState};ids[row.ID]=true
    }
    if err:=validateProjects(d);err!=nil{return d,err}
    return d,nil
}
func save(tx *store.Tx,d document)error{d.Version=3;data,err:=json.Marshal(d);if err!=nil{return ErrState};if len(data)>1048576{return ErrLimit};if err=tx.Write("go-sessions.json",data);err!=nil{return ErrState};return nil}
func validName(name string)bool{
    if !utf8.ValidString(name)||strings.TrimSpace(name)!=name||name==""||utf8.RuneCountInString(name)>128{return false}
    for _,ch:=range name{if unicode.IsControl(ch){return false}};return true
}
func owner(p identity.Principal)bool{return identity.ValidPrincipalID(p.ID)&&p.Username!=""}
func (r *Repository) List(p identity.Principal)([]Record,error){
    m:=r.manager(p);if !m.Allows(p.ID,identity.ReadSession){return nil,ErrNotFound};rows:=[]Record{}
    err:=r.state.Update(func(tx *store.Tx)error{d,err:=r.load(tx);if err!=nil{return err};for _,row:=range d.Sessions{if !row.Deleted&&m.Resolve(row.PrincipalID,row.ID,identity.ReadSession){rows=append(rows,row)}};return nil});return rows,err
}
func (r *Repository) Open(p identity.Principal)(string,error){return r.OpenProject(p,"")}
func (r *Repository) OpenProject(p identity.Principal,name string)(string,error){return r.openPrepared(p,name,nil)}
// OpenPrepared persists a binding before publishing its session. A crash may leave
// an unreachable binding, but never a published session without its launch fence.
func (r *Repository) OpenPrepared(p identity.Principal,prepare func(*store.Tx,string)error)(string,error){
    if prepare==nil{return "",ErrState};return r.openPrepared(p,"",prepare)
}
func (r *Repository) openPrepared(p identity.Principal,name string,prepare func(*store.Tx,string)error)(string,error){
    if !owner(p){return "",ErrNotFound}
    id,err:=r.manager(p).NewID();if err!=nil{return "",ErrState}
    err=r.state.Update(func(tx *store.Tx)error{d,err:=r.load(tx);if err!=nil{return err};if len(d.Sessions)>=1000{return ErrLimit};projectID:="";if name!=""{project,e:=findProject(d,p,name);if e!=nil{return e};if project.Archived{return ErrArchived};if project.Pending{return ErrProjectPending};projectID=project.ID};if prepare!=nil{if err=prepare(tx,id);err!=nil{return err}};d.Sessions=append(d.Sessions,Record{ID:id,PrincipalID:p.ID,Name:id,ProjectID:projectID});return save(tx,d)});return id,err
}
func (r *Repository) Find(p identity.Principal,id string)(Record,error){
    rows,err:=r.List(p);if err!=nil{return Record{},err};for _,row:=range rows{if row.ID==id{return row,nil}};return Record{},ErrNotFound
}
func (r *Repository) Rename(p identity.Principal,id,name string)error{
    if _,err:=r.Find(p,id);err!=nil{return err}
    name=norm.NFC.String(strings.TrimSpace(name))
    if !validName(name)||len(utf16.Encode([]rune(name)))>100||strings.HasPrefix(name,".")||strings.ContainsAny(name,"/\\"){return ErrInvalidName}
    return r.change(p,id,&name)
}
func (r *Repository) Delete(p identity.Principal,id string)error{return r.change(p,id,nil)}
func (r *Repository) change(p identity.Principal,id string,name *string)error{
    if !owner(p){return ErrNotFound}
    return r.state.Update(func(tx *store.Tx)error{
        d,err:=r.load(tx);if err!=nil{return err}
        for i,row:=range d.Sessions{if row.ID==id&&!row.Deleted&&r.manager(p).Resolve(row.PrincipalID,id,identity.NativeAccess){
            if name==nil{d.Sessions[i].Deleted=true}else{if !validName(*name){return ErrInvalidName};d.Sessions[i].Name=*name};return save(tx,d)
        }}
        return ErrNotFound
    })
}

// Find includes archived records for administration; launch paths must use Usable.
func (r *Repository) Usable(p identity.Principal,id string)(Record,error){
    row,err:=r.Find(p,id);if err!=nil{return row,err};if row.Archived{return Record{},ErrArchived};if row.ProjectID!=""{project,e:=r.ProjectByID(p,row.ProjectID);if e!=nil{return Record{},e};if project.Archived||project.Pending{return Record{},ErrArchived}};return row,nil
}
func (r *Repository) Archive(p identity.Principal,id string,archived bool)error{
    if !owner(p){return ErrNotFound}
    return r.state.Update(func(tx *store.Tx)error{
        d,err:=r.load(tx);if err!=nil{return err}
        for i,row:=range d.Sessions{if row.ID==id&&!row.Deleted&&r.manager(p).Resolve(row.PrincipalID,id,identity.NativeAccess){d.Sessions[i].Archived=archived;return save(tx,d)}}
        return ErrNotFound
    })
}
// ImportState includes tombstones only for a caller-owned deterministic import ID.
func (r *Repository) ImportState(p identity.Principal,id string)(bool,bool,error){
    if !owner(p)||!identity.ValidPrincipalID(id){return false,false,ErrNotFound};found,deleted:=false,false
    err:=r.state.Update(func(tx *store.Tx)error{d,e:=r.load(tx);if e!=nil{return e};for _,row:=range d.Sessions{if row.ID==id{if row.PrincipalID!=p.ID{return ErrNotFound};found=true;deleted=row.Deleted}};return nil});return found,deleted,err
}
func (r *Repository) PublishImport(p identity.Principal,id string,prepare func(*store.Tx)error)error{
    if !owner(p)||!identity.ValidPrincipalID(id)||prepare==nil{return ErrState}
    return r.state.Update(func(tx *store.Tx)error{d,e:=r.load(tx);if e!=nil{return e};for _,row:=range d.Sessions{if row.ID==id{return ErrState}};if len(d.Sessions)>=1000{return ErrLimit};if e=prepare(tx);e!=nil{return e};d.Sessions=append(d.Sessions,Record{ID:id,PrincipalID:p.ID,Name:id});return save(tx,d)})
}
