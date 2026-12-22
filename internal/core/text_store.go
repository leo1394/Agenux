package core

import (
    "agenux-cli/internal/session"
    "agenux-cli/internal/store"
    "database/sql"
    "encoding/json"
    "os"
    "path/filepath"
    "strconv"
)

const consumerSchema=`
CREATE TABLE sessions(sid TEXT PRIMARY KEY,owner TEXT NOT NULL,agent TEXT NOT NULL,model TEXT NOT NULL,claimed TEXT NOT NULL);
CREATE INDEX owners ON sessions(owner,sid);
CREATE TABLE messages(seq INTEGER PRIMARY KEY,sid TEXT REFERENCES sessions,mid TEXT UNIQUE,k TEXT,body BLOB NOT NULL,requests INTEGER DEFAULT 0,tokens INTEGER DEFAULT 0,UNIQUE(sid,k));
CREATE INDEX history ON messages(sid,seq);
CREATE TABLE events(seq INTEGER PRIMARY KEY,sid TEXT REFERENCES sessions,mid TEXT REFERENCES messages(mid),cursor TEXT,kind TEXT,body TEXT,UNIQUE(sid,cursor));
CREATE INDEX stream ON events(sid,seq);
CREATE TABLE usage(day TEXT,partition TEXT,turns INTEGER NOT NULL,PRIMARY KEY(day,partition));
CREATE TABLE tasks(mid TEXT PRIMARY KEY REFERENCES messages(mid),sid TEXT UNIQUE REFERENCES sessions,state TEXT,epoch INTEGER,day TEXT,partitions BLOB,deadline INTEGER,checkpoint BLOB,result BLOB);
CREATE TABLE tool_cursors(cid TEXT PRIMARY KEY,sid TEXT REFERENCES sessions,seq INTEGER NOT NULL);
CREATE TABLE receipts(cid TEXT PRIMARY KEY,mid TEXT REFERENCES messages(mid),binding TEXT,proof TEXT,digest TEXT,tool BLOB);
PRAGMA user_version=1;`

func(g *TextService)openConversations()error{
    marker:=filepath.Join(g.root,"consumer-sqlite.json")
    var schema int
    err:=store.ReadJSON(marker,64,&schema)
    if !os.IsNotExist(err)&&(err!=nil||schema!=1){return session.ErrState}
    if schema==1{
        if st,e:=os.Lstat(filepath.Join(g.root,"consumer.sqlite"));e!=nil||st.Size()==0{return session.ErrState}
    }
    db,err:=store.OpenConsumer(g.root);if err!=nil{return err}
    g.db=db
    tx,err:=db.Begin();if err!=nil{return err}
    defer tx.Rollback()
    var version int
    if err=tx.QueryRow("PRAGMA user_version").Scan(&version);err!=nil{return err}
    switch version{
    case 0:
        if schema!=0{return session.ErrState}
        if _,err=tx.Exec(consumerSchema);err!=nil{return err}
    case 1:
        if err=recoverTasks(tx);err!=nil{return err}
    default:return session.ErrState
    }
    // Additive metadata only. Existing conversations have no provable grant attribution.
    if _,err=tx.Exec(`CREATE TABLE IF NOT EXISTS agent_usage(ref TEXT PRIMARY KEY,device TEXT NOT NULL,seen INTEGER NOT NULL);
        CREATE INDEX IF NOT EXISTS agent_usage_time ON agent_usage(seen)`);err!=nil{return err}
    if err=tx.Commit();err!=nil{return err}
    if schema==0{return store.SaveJSON(marker,1)}
    return store.SyncDir(g.root)
}

func insertMessage(tx *sql.Tx,id string,t session.TextTurn)error{
    t.Chunks=nil
    data,err:=json.Marshal(t);if err!=nil{return err}
    _,err=tx.Exec("INSERT INTO messages(sid,mid,k,body) VALUES(?,?,?,?)",id,t.ID,t.Key,data)
    return err
}

func appendEvent(tx *sql.Tx,id string,e TextEvent)error{
    _,err:=tx.Exec("INSERT INTO events(sid,mid,cursor,kind,body) VALUES(?,?,?,?,?)",id,e.Message,e.Cursor,e.Kind,e.Text)
    return err
}

func(g *TextService)newConversation(m session.Manager)(string,error){
    return insertConversation(g.db,m)
}

func insertConversation(db interface{Exec(string,...any)(sql.Result,error)},m session.Manager)(string,error){
    id,err:=m.NewID();if err!=nil{return "",err}
    result,err:=db.Exec("INSERT INTO sessions SELECT ?,?,'','','' WHERE (SELECT count(*) FROM sessions WHERE owner=?)<1000",id,m.Owner(),m.Owner())
    if err!=nil{return "",err}
    if n,_:=result.RowsAffected();n!=1{return "",session.ErrLimit}
    return id,nil
}

func(g *TextService)conversations(m session.Manager)([]string,error){
    rows,err:=g.db.Query("SELECT sid FROM sessions WHERE owner=? ORDER BY sid",m.Owner());if err!=nil{return nil,err}
    defer rows.Close()
    ids:=[]string{}
    for rows.Next(){
        var id string
        if err=rows.Scan(&id);err!=nil{return nil,err}
        ids=append(ids,id)
    }
    return ids,rows.Err()
}

func(g *TextService)transfer(account,guest session.Manager,id string)error{
    marker:=textDigest("claim",guest.Owner(),account.Owner(),id)
    tx,err:=g.db.Begin();if err!=nil{return err}
    defer tx.Rollback()
    var owner,claimed string
    var busy,count int
    err=tx.QueryRow(`SELECT owner,claimed,EXISTS(SELECT 1 FROM tasks WHERE sid=?),
        (SELECT count(*) FROM sessions WHERE owner=?) FROM sessions WHERE sid=?`,id,account.Owner(),id).Scan(&owner,&claimed,&busy,&count)
    if err==sql.ErrNoRows{return session.ErrNotFound}
    if err!=nil{return err}
    if owner==account.Owner()&&claimed==marker{return nil}
    if owner!=guest.Owner(){return session.ErrNotFound}
    if busy!=0{return session.ErrTextBusy}
    if count>=1000{return session.ErrLimit}
    if _,err=tx.Exec("UPDATE sessions SET owner=?,claimed=? WHERE sid=?",account.Owner(),marker,id);err!=nil{return err}
    if err=tx.Commit();err!=nil{return err}
    g.notify(filepath.Join(g.root,guest.Owner(),id))
    return nil
}

func readEvents(db session.Reader,owner,id,last string,limit int)([]TextEvent,error){
    var seq int64
    err:=db.QueryRow(`SELECT COALESCE((SELECT seq FROM events WHERE sid=? AND cursor=?),0)
        FROM sessions WHERE owner=? AND sid=?`,id,last,owner,id).Scan(&seq)
    if err==sql.ErrNoRows{return nil,session.ErrNotFound}
    if err!=nil{return nil,err}
    if last!=""&&seq==0{
        err=db.QueryRow("SELECT seq FROM tool_cursors WHERE sid=? AND cid=?",id,last).Scan(&seq)
        if err==sql.ErrNoRows{return nil,ErrTextCursor}
        if err!=nil{return nil,err}
    }
    if limit==0{limit=-1}
    rows,err:=db.Query("SELECT cursor,kind,mid,body FROM events WHERE sid=? AND seq>? ORDER BY seq LIMIT ?",id,seq,limit)
    if err!=nil{return nil,err}
    defer rows.Close()
    var out []TextEvent
    for rows.Next(){
        var e TextEvent
        if err=rows.Scan(&e.Cursor,&e.Kind,&e.Message,&e.Text);err!=nil{return nil,err}
        out=append(out,e)
    }
    return out,rows.Err()
}

func refund(tx *sql.Tx,day string,keys []byte)error{
    var partitions []string
    if json.Unmarshal(keys,&partitions)!=nil{return session.ErrState}
    for _,k:=range partitions{
        if _,err:=tx.Exec("UPDATE usage SET turns=turns-1 WHERE day=? AND partition=? AND turns>0",day,k);err!=nil{return err}
    }
    return nil
}

// Only queued work is known not to have run. Authorization lives in memory,
// so a restart can never replay a paid request or an unconfirmed host write.
func recoverTasks(tx *sql.Tx)error{
    for{
        var sid,state,day string
        var raw,keys []byte
        err:=tx.QueryRow("SELECT tasks.sid,state,day,partitions,body FROM tasks JOIN messages USING(mid) LIMIT 1").Scan(&sid,&state,&day,&keys,&raw)
        if err==sql.ErrNoRows{return nil}
        if err!=nil{return err}
        var t session.TextTurn
        if json.Unmarshal(raw,&t)!=nil{return session.ErrState}
        t.Status,t.Failure="error","interrupted"
        if state=="waiting"{t.Failure="unknown_outcome"}
        if state=="queued"{if err=refund(tx,day,keys);err!=nil{return err}}
        if err=finishTurn(tx,sid,t);err!=nil{return err}
    }
}

func finishTurn(tx *sql.Tx,id string,t session.TextTurn)error{
    t.Chunks=nil
    raw,err:=json.Marshal(t);if err!=nil{return err}
    if _,err=tx.Exec("UPDATE messages SET body=? WHERE sid=? AND mid=?",raw,id,t.ID);err!=nil{return err}
    if _,err=tx.Exec("DELETE FROM tasks WHERE mid=?",t.ID);err!=nil{return err}
    return appendEvent(tx,id,textEvents(session.TextSession{ID:id,Turns:[]session.TextTurn{t}})[0])
}

// Each execution generation fences every append, including its terminal write.
func(g *TextService)saveStep(row session.TextSession,j *textJob)error{
    tx,err:=g.db.Begin();if err!=nil{return err}
    defer tx.Rollback()
    t:=row.Turns[len(row.Turns)-1]
    var state,day string
    var keys []byte
    err=tx.QueryRow("SELECT state,day,partitions FROM tasks WHERE sid=? AND mid=? AND epoch=?",row.ID,t.ID,j.epoch).Scan(&state,&day,&keys)
    if err!=nil{return err}
    if t.Status=="running"&&state!="running"{return session.ErrState}
    if j.written==0&&row.Agent!=""{
        if _,err=tx.Exec("UPDATE sessions SET agent=?,model=? WHERE sid=?",row.Agent,row.Model,row.ID);err!=nil{return err}
    }
    for n:=j.written;n<len(t.Chunks);n++{
        event:=TextEvent{textDigest(row.ID,t.ID,strconv.Itoa(n)),"delta",t.ID,t.Chunks[n]}
        if err=appendEvent(tx,row.ID,event);err!=nil{return err}
    }
    if t.Status!="running"{
        if state=="queued"{if err=refund(tx,day,keys);err!=nil{return err}}
        if state=="waiting"{t.Failure="unknown_outcome"}
        if _,err=tx.Exec("UPDATE messages SET requests=?,tokens=? WHERE mid=?",j.requests,j.tokens,t.ID);err!=nil{return err}
        if err=finishTurn(tx,row.ID,t);err!=nil{return err}
    }
    if err=tx.Commit();err!=nil{return err}
    j.written=len(t.Chunks)
    g.notify(j.handle.Key())
    return nil
}

// Admission needs only the matching retry, the active turn, and the last
// three intent candidates. Load the full model history only after dispatch.
func(g *TextService)admissionHistory(owner,id,key string)(session.TextSession,int,error){
    row:=session.TextSession{ID:id}
    var count int
    err:=g.db.QueryRow(`SELECT agent,model,(SELECT count(*) FROM messages WHERE sid=?)
        FROM sessions WHERE owner=? AND sid=?`,id,owner,id).Scan(&row.Agent,&row.Model,&count)
    if err==sql.ErrNoRows{return row,0,session.ErrNotFound}
    if err!=nil{return row,0,err}
    rows,err:=g.db.Query(`SELECT body FROM messages WHERE sid=? AND (k=? OR seq IN
        (SELECT seq FROM messages WHERE sid=? ORDER BY seq DESC LIMIT 3)) ORDER BY seq`,id,key,id)
    if err!=nil{return row,0,err}
    defer rows.Close()
    for rows.Next(){
        var raw []byte
        var t session.TextTurn
        if rows.Scan(&raw)!=nil||json.Unmarshal(raw,&t)!=nil{return row,0,session.ErrState}
        row.Turns=append(row.Turns,t)
    }
    return row,count,rows.Err()
}
