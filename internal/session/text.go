package session

import (
    "database/sql"
    "agenux-cli/internal/identity"
    "errors"
    "os"
    "path/filepath"
)

type TextTurn struct {
    Key, ID, Input, Output, Status string
    Chunks []string
    PageDigest string `json:",omitempty"`
    ToolBinding string `json:",omitempty"`
    IntentPartition string `json:",omitempty"`
    Submitted int64 `json:",omitempty"`
    Failure string `json:",omitempty"`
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
    id,key string
    action identity.Action
    db *sql.DB
}
func(h TextHandle)CanReadAttachments()bool{return h.manager.Resolve(h.manager.Owner(),h.id,identity.ReadAttachment)}
// Key scopes in-memory locks and notifications. No transcript file is opened.
func(h TextHandle)Key()string{return h.key}
func(h TextHandle)CanSend(root,instance,id string)bool{
    return h.key==filepath.Join(root,h.manager.target.Owner,id)&&h.action==identity.SendText&&h.manager.target.Instance==instance&&h.id==id&&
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
    return TextHandle{m,id,filepath.Join(dir,id),action,nil},nil
}

var ErrTextBusy=errors.New("text session busy")
