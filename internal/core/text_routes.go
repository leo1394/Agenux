package core

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "database/sql"
)

// The router locates an instance by random session ID. Ownership, including
// anonymous claim transfers, is always checked against the local database.
func(g *TextService)RouteBinding()(root,id,kind string){
    _,id,kind=g.broker.Binding()
    return g.root,id,kind
}

func(g *TextService)SuspendOnToolWait()bool{
    s:=g.limits.Scheduler
    contract:=g.instance.agent.Application()
    if s==nil||g.limits.HTTPSSlotMode!=SlotMultiplexed||!contract.HostTools||!contract.Checkpoint{return false}
    return s.SuspendOnToolWait
}

// Reconcile before accepting requests. This also covers imported sessions
// and a crash between committing a session and publishing its route.
func(g *TextService)PrepareRoutes(publish func(string)error)error{
    g.mu.Lock();defer g.mu.Unlock()
    if g.db==nil{return ErrConfig}
    if _,err:=g.db.Exec("CREATE TABLE IF NOT EXISTS route_creates(k TEXT PRIMARY KEY,sid TEXT UNIQUE NOT NULL REFERENCES sessions)");err!=nil{return err}
    rows,err:=g.db.Query("SELECT sid FROM sessions");if err!=nil{return err}
    defer rows.Close()
    for rows.Next(){
        var id string
        if err=rows.Scan(&id);err!=nil{return err}
        if err=publish(id);err!=nil{return err}
    }
    return rows.Err()
}

func(g *TextService)CreateRouted(m session.Manager,key string)(string,error){
    if key==""{return g.Create(m)}
    if !textKey.MatchString(key){return "",ErrTextInput}
    g.mu.Lock();defer g.mu.Unlock()
    if err:=g.check(m,identity.OpenSession);err!=nil{return "",err}
    if g.db==nil{return "",ErrConfig}
    tx,err:=g.db.Begin();if err!=nil{return "",err}
    defer tx.Rollback()
    digest:=textDigest("route-create",m.Owner(),key)
    var id,owner string
    err=tx.QueryRow("SELECT s.sid,s.owner FROM route_creates r JOIN sessions s ON r.sid=s.sid WHERE r.k=?",digest).Scan(&id,&owner)
    if err==nil{
        if owner!=m.Owner(){return "",session.ErrNotFound}
        return id,nil
    }
    if err!=sql.ErrNoRows{return "",err}
    id,err=insertConversation(tx,m);if err!=nil{return "",err}
    if _,err=tx.Exec("INSERT INTO route_creates VALUES(?,?)",digest,id);err!=nil{return "",err}
    return id,tx.Commit()
}
