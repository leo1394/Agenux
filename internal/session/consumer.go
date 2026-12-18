package session

import (
    "database/sql"
    "encoding/json"
)

// A database handle still requires the same owner, action and instance checks
// as the original filesystem capability. Never fall back to a stale JSON copy.
func(h TextHandle)WithDB(db *sql.DB)TextHandle{h.db=db;return h}
func(h TextHandle)Read()(TextSession,error){
    if h.db==nil{return TextSession{},ErrState}
    return LoadConversation(h.db,h.manager.Owner(),h.id)
}

type Reader interface{
    QueryRow(string,...any)*sql.Row
    Query(string,...any)(*sql.Rows,error)
}

func LoadConversation(db Reader,owner,id string)(TextSession,error){
    row:=TextSession{ID:id}
    err:=db.QueryRow("SELECT agent,model,claimed FROM sessions WHERE owner=? AND sid=?",owner,id).Scan(&row.Agent,&row.Model,&row.ClaimedFrom)
    if err==sql.ErrNoRows{return row,ErrNotFound}
    if err!=nil{return row,err}
    rows,err:=db.Query("SELECT body FROM messages JOIN sessions USING(sid) WHERE owner=? AND sid=? ORDER BY seq",owner,id)
    if err!=nil{return row,err}
    defer rows.Close()
    for rows.Next(){
        var raw []byte
        var t TextTurn
        if rows.Scan(&raw)!=nil||json.Unmarshal(raw,&t)!=nil{return row,ErrState}
        row.Turns=append(row.Turns,t)
    }
    return row,rows.Err()
}
