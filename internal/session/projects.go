package session

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/store"
    "crypto/rand"
    "errors"
    "fmt"
    "sort"
    "strings"
    "unicode/utf16"
    "golang.org/x/text/unicode/norm"
)

var ErrProject=errors.New("PROJECT_NOT_FOUND")
var ErrProjectExists=errors.New("PROJECT_EXISTS")
var ErrProjectPending=errors.New("PROJECT_PROVISIONING_PENDING")
var ErrProjectSessions=errors.New("Project has sessions; delete them first")
type Project struct{ID string `json:"id"`;PrincipalID string `json:"principalId"`;Name string `json:"name"`;Archived bool `json:"archived,omitempty"`;Deleted bool `json:"deleted,omitempty"`;Pending bool `json:"pending,omitempty"`}
func projectName(name string)(string,error){
    name=norm.NFC.String(strings.TrimSpace(name))
    if !validName(name)||len(utf16.Encode([]rune(name)))>100||strings.HasPrefix(name,".")||strings.ContainsAny(name,"/\\"){return "",ErrInvalidName};return name,nil
}
func validateProjects(d document)error{
    if len(d.Projects)>1000||d.Version<3&&len(d.Projects)>0{return ErrState}
    ids:=map[string]Project{};names:=map[string]bool{}
    for _,p:=range d.Projects{
        name,err:=projectName(p.Name);if err!=nil||name!=p.Name||!identity.ValidPrincipalID(p.ID)||!identity.ValidPrincipalID(p.PrincipalID)||ids[p.ID].ID!=""{return ErrState}
        key:=p.PrincipalID+":"+p.Name;if !p.Deleted&&names[key]{return ErrState};if !p.Deleted{names[key]=true};ids[p.ID]=p
    }
    for _,r:=range d.Sessions{if r.ProjectID==""{continue};p,ok:=ids[r.ProjectID];if d.Version<3||!ok||p.PrincipalID!=r.PrincipalID||!r.Deleted&&(p.Deleted||p.Pending){return ErrState}}
    return nil
}
func findProject(d document,p identity.Principal,name string)(Project,error){
    name,err:=projectName(name);if err!=nil{return Project{},err}
    for _,v:=range d.Projects{if v.PrincipalID==p.ID&&v.Name==name&&!v.Deleted{return v,nil}};return Project{},ErrProject
}
func (r *Repository) Projects(p identity.Principal)([]Project,error){
    if !owner(p){return nil,ErrProject};rows:=[]Project{}
    err:=r.state.Update(func(tx *store.Tx)error{d,e:=r.load(tx);if e!=nil{return e};for _,v:=range d.Projects{if v.PrincipalID==p.ID&&!v.Deleted{rows=append(rows,v)}};return nil})
    sort.Slice(rows,func(i,j int)bool{return rows[i].Name<rows[j].Name});return rows,err
}
func (r *Repository) ProjectByID(p identity.Principal,id string)(Project,error){rows,e:=r.Projects(p);if e!=nil{return Project{},e};for _,v:=range rows{if v.ID==id{return v,nil}};return Project{},ErrProject}
func (r *Repository) ProjectNamed(p identity.Principal,name string)(Project,error){
    name,e:=projectName(name);if e!=nil{return Project{},e};rows,e:=r.Projects(p);if e!=nil{return Project{},e};for _,v:=range rows{if v.Name==name{return v,nil}};return Project{},ErrProject
}
// Reserve before privileged provisioning. Retry only reconciles the same ID;
// a deleted name receives a fresh directory and never inherits prior files.
func (r *Repository) ReserveProject(p identity.Principal,name string)(Project,error){
    if !owner(p){return Project{},ErrProject};name,err:=projectName(name);if err!=nil{return Project{},err};var result Project
    err=r.state.Update(func(tx *store.Tx)error{
        d,e:=r.load(tx);if e!=nil{return e};existing,e:=findProject(d,p,name)
        if e==nil{if existing.Pending{result=existing;return nil};return ErrProjectExists};if e!=ErrProject{return e}
        if len(d.Projects)>=1000{return ErrLimit};var b [16]byte;if _,e=rand.Read(b[:]);e!=nil{return e};b[6]=b[6]&15|64;b[8]=b[8]&63|128
        result=Project{ID:fmt.Sprintf("%x-%x-%x-%x-%x",b[:4],b[4:6],b[6:8],b[8:10],b[10:]),PrincipalID:p.ID,Name:name,Pending:true}
        d.Projects=append(d.Projects,result);return save(tx,d)
    });return result,err
}
func (r *Repository) ReadyProject(p identity.Principal,id string)error{return r.changeProject(p,id,func(v *Project,d document)error{v.Pending=false;return nil})}
func (r *Repository) ArchiveProject(p identity.Principal,id string,value bool)error{return r.changeProject(p,id,func(v *Project,d document)error{if v.Pending{return ErrProjectPending};v.Archived=value;return nil})}
func (r *Repository) DeleteProject(p identity.Principal,id string)error{return r.changeProject(p,id,func(v *Project,d document)error{for _,row:=range d.Sessions{if !row.Deleted&&row.PrincipalID==p.ID&&row.ProjectID==id{return ErrProjectSessions}};v.Deleted=true;return nil})}
func (r *Repository) changeProject(p identity.Principal,id string,change func(*Project,document)error)error{
    if !owner(p){return ErrProject};return r.state.Update(func(tx *store.Tx)error{d,e:=r.load(tx);if e!=nil{return e};for i,v:=range d.Projects{if v.ID==id&&v.PrincipalID==p.ID&&!v.Deleted{if e=change(&v,d);e!=nil{return e};d.Projects[i]=v;return save(tx,d)}};return ErrProject})
}
