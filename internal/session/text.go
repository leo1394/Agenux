package session

import (
    "crypto/sha256"
    "encoding/base64"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/store"
    "encoding/json"
    "errors"
    "os"
    "path/filepath"
    "strings"
)

type TextTurn struct {
    Key, ID, Input, Output, Status string
    Chunks []string
    ToolBinding string `json:",omitempty"`
    Attachments []string `json:",omitempty"`
}

type TextSession struct {
    ID string
    Turns []TextTurn
    Agent string `json:",omitempty"`
    Model string `json:",omitempty"`
    ClaimedFrom string `json:",omitempty"`
}

// TextHandle binds the checked owner to a single storage location. Native
// callers cannot resolve a text session or obtain a text execution capability.
type TextHandle struct{
    manager Manager
    id,path string
    action identity.Action
}
func(h TextHandle)CanReadAttachments()bool{return h.manager.Resolve(h.manager.Owner(),h.id,identity.ReadAttachment)}
func(h TextHandle)Path()string{return h.path}
func(h TextHandle)CanSend(root,instance,id string)bool{
    return h.path==filepath.Join(root,h.manager.target.Owner,id+".json")&&h.action==identity.SendText&&h.manager.target.Instance==instance&&h.id==id&&
        h.manager.target.Realm==identity.Consumer&&h.manager.Resolve(h.manager.target.Owner,id,identity.SendText)
}

func(m Manager)textDir(root string,action identity.Action)(string,error){
    if m.target.Realm!=identity.Consumer||!m.Allows(m.target.Owner,action)||!filepath.IsAbs(root){return "",ErrNotFound}
    dir:=filepath.Join(root,m.target.Owner)
    st,err:=os.Lstat(dir)
    if err==nil&&(!st.IsDir()||st.Mode().Perm()&0077!=0)||err!=nil&&!os.IsNotExist(err){return "",ErrState}
    return dir,nil
}
func(m Manager)Text(root,id string,action identity.Action)(TextHandle,error){
    dir,err:=m.textDir(root,action)
    if err!=nil||!m.Resolve(m.target.Owner,id,action){return TextHandle{},ErrNotFound}
    return TextHandle{m,id,filepath.Join(dir,id+".json"),action},nil
}
func(m Manager)CreateText(root string)(string,error){
    id,err:=m.NewID();if err!=nil{return "",err}
    h,err:=m.Text(root,id,identity.OpenSession);if err!=nil{return "",err}
    dir:=filepath.Dir(h.path)
    if err=os.MkdirAll(dir,0700);err!=nil{return "",err}
    files,err:=os.ReadDir(dir);if err!=nil{return "",err}
    if len(files)>=1000{return "",ErrLimit}
    if _,err=os.Lstat(h.path);!os.IsNotExist(err){return "",ErrState}
    return id,SaveText(h.path,TextSession{ID:id})
}
func(m Manager)ListText(root string)([]string,error){
    dir,err:=m.textDir(root,identity.ReadSession);if err!=nil{return nil,err}
    files,err:=os.ReadDir(dir)
    if err!=nil&&!os.IsNotExist(err){return nil,err}
    ids:=[]string{}
    for _,f:=range files{
        id,ok:=strings.CutSuffix(f.Name(),".json")
        if ok&&f.Type().IsRegular()&&m.Resolve(m.target.Owner,id,identity.ReadSession){ids=append(ids,id)}
    }
    return ids,nil
}

func ReadText(path string)(TextSession,error){
    var row TextSession
    if err:=store.ReadJSON(path,512<<20,&row);err!=nil{return row,err}
    if filepath.Base(path)!=row.ID+".json"{return row,ErrState}
    return row,nil
}

func SaveText(path string,row TextSession)error{return store.SaveJSON(path,row)}

var ErrTextBusy=errors.New("text session busy")

// The sole writer owns an exclusive lock on the storage root. The rename is
// the commit point. A crash before it leaves the source accessible only to
// the original owner. A retry after it can only acknowledge that same pair.
func(m Manager)ClaimText(root,id string,from Manager)error{
    if !m.CanClaim(from){return ErrNotFound}
    guest,err:=from.Text(root,id,identity.ReadSession);if err!=nil{return err}
    account,err:=m.Text(root,id,identity.OpenSession);if err!=nil{return err}
    src,dst:=guest.path,account.path
    data,_:=json.Marshal([]string{"claim",from.target.Owner,m.target.Owner,id})
    digest:=sha256.Sum256(data)
    marker:=base64.RawURLEncoding.EncodeToString(digest[:])
    if existing,err:=ReadText(dst);err==nil{
        if existing.ClaimedFrom==marker{return nil}
        return ErrNotFound
    }else if !os.IsNotExist(err){return ErrState}
    row,err:=ReadText(src)
    if os.IsNotExist(err){return ErrNotFound}
    if err!=nil{return ErrState}
    for _,t:=range row.Turns{if t.Status=="running"{return ErrTextBusy}}
    if os.MkdirAll(filepath.Dir(dst),0700)!=nil{return ErrState}
    files,err:=os.ReadDir(filepath.Dir(dst))
    if err!=nil{return ErrState}
    if len(files)>=1000{return ErrLimit}
    row.ClaimedFrom=marker
    if SaveText(src,row)!=nil || os.Rename(src,dst)!=nil{return ErrState}
    for _,dir:=range []string{filepath.Dir(dst),filepath.Dir(src),root}{
        if store.SyncDir(dir)!=nil{return ErrState}
    }
    return nil
}

// Mark interrupted requests failed while holding the exclusive startup lock.
// Do not traverse symlinks or replay a potentially billable request.
func RecoverText(root string)error{
    owners,err:=os.ReadDir(root);if err!=nil{return err}
    for _,owner:=range owners{
        if !owner.IsDir(){continue}
        dir:=filepath.Join(root,owner.Name())
        entries,err:=os.ReadDir(dir);if err!=nil{return err}
        for _,file:=range entries{
            id,ok:=strings.CutSuffix(file.Name(),".json");if !ok{continue}
            if !textID.MatchString(id)||!file.Type().IsRegular(){return ErrState}
            name:=filepath.Join(dir,file.Name())
            row,err:=ReadText(name);if err!=nil{return err}
            if n:=len(row.Turns);n>0&&row.Turns[n-1].Status=="running"{
                row.Turns[n-1].Status="error"
                if err=SaveText(name,row);err!=nil{return err}
            }
        }
    }
    return nil
}
