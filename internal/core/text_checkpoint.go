package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/consumerstats"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "context"
    "crypto/aes"
    "crypto/cipher"
    "crypto/rand"
    "database/sql"
    "encoding/json"
    "time"
    "strconv"
)

func(h *hostChannel)HostStep()*adapter.HostStep{return h.step}

func(j *textJob)signal(){
    g:=j.service
    g.mu.Lock();defer g.mu.Unlock()
    g.notify(j.handle.Key())
}

// A per-turn, memory-only key makes a checkpoint unusable after the live
// authorization disappears. Bind ciphertext to both message and generation.
type checkpoint struct{
    Step *adapter.HostStep
    Call string
    Claim ToolClaim
}

func(j *textJob)seal(mid string,value any)([]byte,error){
    data,err:=json.Marshal(value);if err!=nil{return nil,err}
    if j.key==nil{
        var key [32]byte
        if _,err=rand.Read(key[:]);err!=nil{return nil,err}
        block,err:=aes.NewCipher(key[:]);if err!=nil{return nil,err}
        j.key,err=cipher.NewGCM(block);if err!=nil{return nil,err}
    }
    nonce:=make([]byte,j.key.NonceSize())
    if _,err=rand.Read(nonce);err!=nil{return nil,err}
    return j.key.Seal(nonce,nonce,data,j.binding(mid)),nil
}

func(j *textJob)binding(mid string)[]byte{
    return []byte(textDigest(j.handle.Key(),mid,j.channel.binding.ID,j.channel.access.intentPartition(),strconv.Itoa(j.epoch)))
}

func(j *textJob)wait(ctx context.Context,mid string)error{
    h,g:=j.channel,j.service
    if h==nil||h.step==nil||h.staged==nil||len(h.step.Payload)==0||h.step.Result!=""{return session.ErrState}
    call:=h.staged
    h.staged=nil
    bound,cancel:=context.WithDeadline(ctx,time.Unix(call.claim.Expires,0));defer cancel()
    blob,err:=j.seal(mid,checkpoint{h.step,call.id,call.claim});if err!=nil{return err}
    if !j.current(bound)||bound.Err()!=nil{return identity.ErrRevoked}
    g.mu.Lock()
    h.mu.Lock()
    // Reserve a maximum-size encrypted receipt before exposing the ticket.
    // New submissions must not crowd out a write that has already happened.
    reserve:=64<<10
    if call.tool.Server=="builtin"&&call.tool.Name=="app_snapshot"{reserve=adapter.MaxSnapshotReply}
    size:=len(blob)+reserve+j.key.NonceSize()+j.key.Overhead()
    if !j.fits(size){
        err=session.ErrLimit
    }else if err=j.suspend(mid,call.id,blob);err==nil{
        j.charge(size)
        j.checkpointBytes=size
        h.step=&adapter.HostStep{Version:1,Agent:h.step.Agent,Revision:h.step.Revision}
        h.pending=call
        g.notify(j.handle.Key())
    }
    h.mu.Unlock()
    g.mu.Unlock()
    if err!=nil{return err}
    blob=nil
    start:=time.Now()
    consumerstats.Waiting.Add(1)
    defer func(){
        consumerstats.Waiting.Add(-1)
        consumerstats.ToolTime.Observe(time.Since(start))
        g.mu.Lock()
        h.mu.Lock();h.pending=nil;h.mu.Unlock()
        g.mu.Unlock()
    }()
    select{
    case <-bound.Done():return bound.Err()
    case <-h.stopped:return identity.ErrRevoked
    case result,ok:=<-call.reply:
        if !ok{h.HostFailure(errHostTool);return errHostTool}
        if bound.Err()!=nil||!j.current(ctx){return identity.ErrRevoked}
        var args map[string]json.RawMessage
        if json.Unmarshal(call.claim.Args,&args)!=nil{return session.ErrState}
        h.intent.observe(call.tool,args,result)
        return nil
    }
}

func(j *textJob)suspend(mid,cid string,data []byte)error{
    tx,err:=j.service.db.Begin();if err!=nil{return err}
    defer tx.Rollback()
    result,err:=tx.Exec("UPDATE tasks SET state='waiting',checkpoint=? WHERE mid=? AND state='running' AND epoch=?",data,mid,j.epoch)
    if err!=nil{return err}
    if n,_:=result.RowsAffected();n!=1{return session.ErrState}
    if _,err=tx.Exec(`INSERT INTO tool_cursors SELECT ?,sid,COALESCE((SELECT max(seq) FROM events WHERE events.sid=tasks.sid),0)
        FROM tasks WHERE mid=?`,cid,mid);err!=nil{return err}
    return tx.Commit()
}

func(j *textJob)restore(mid string)error{
    var data,result []byte
    err:=j.service.db.QueryRow("SELECT checkpoint,result FROM tasks WHERE mid=? AND state='ready' AND epoch=?",mid,j.epoch).Scan(&data,&result)
    if err!=nil{return err}
    n:=j.key.NonceSize()
    if len(data)<=n||len(result)<=n{return session.ErrState}
    raw,err:=j.key.Open(nil,data[:n],data[n:],j.binding(mid))
    var saved checkpoint
    if err!=nil||json.Unmarshal(raw,&saved)!=nil||saved.Step==nil||saved.Step.Version!=1||
        saved.Step.Agent!=j.service.instance.agent.Type||saved.Step.Revision!=j.channel.step.Revision||len(saved.Step.Payload)==0||saved.Step.Result!=""{return session.ErrState}
    reply,err:=j.key.Open(nil,result[:n],result[n:],j.binding(mid+saved.Call))
    if err!=nil||!json.Valid(reply){return session.ErrState}
    saved.Step.Result=string(reply)
    j.channel.step=saved.Step
    return nil
}

// The receipt and Ready transition commit together before HTTP acknowledgement.
// A retry can prove equality even after the worker and channel have gone away.
func(j *textJob)acknowledge(mid string,task *hostCall,raw []byte)error{
    h:=j.channel
    sealed,err:=j.seal(mid+task.id,json.RawMessage(raw));if err!=nil{return err}
    tx,err:=j.service.db.Begin();if err!=nil{return err}
    defer tx.Rollback()
    tool,_:=json.Marshal(adapter.HostTool{Name:task.tool.Name,Server:task.tool.Server,Scope:task.tool.Scope})
    if _,err=tx.Exec("INSERT INTO receipts VALUES(?,?,?,?,?,?)",task.id,mid,textDigest(h.binding.ID,h.access.intentPartition()),textDigest(task.claim.Ticket),textDigest(string(raw)),tool);err!=nil{return err}
    result,err:=tx.Exec("UPDATE tasks SET state='ready',result=? WHERE mid=? AND state='waiting' AND epoch=?",sealed,mid,j.epoch)
    if err!=nil{return err}
    if n,_:=result.RowsAffected();n!=1{return session.ErrState}
    if err=tx.Commit();err!=nil{return err}
    return nil
}

func(g *TextService)replayed(m session.Manager,a ToolAccess,sid,mid,binding,cid,ticket string,result *ToolReply)(bool,error){
    if !g.supportsTools(m){return false,identity.ErrRevoked}
    var digest string
    var data []byte
    err:=g.db.QueryRow(`SELECT digest,tool FROM receipts JOIN messages USING(mid) JOIN sessions USING(sid)
        WHERE owner=? AND sid=? AND mid=? AND cid=? AND binding=? AND proof=?`,m.Owner(),sid,mid,cid,textDigest(binding,a.intentPartition()),textDigest(ticket)).Scan(&digest,&data)
    if err==sql.ErrNoRows{return false,nil}
    if err!=nil{return false,err}
    var tool adapter.HostTool
    if json.Unmarshal(data,&tool)!=nil||!a.allows(tool){return false,identity.ErrRevoked}
    raw,err:=json.Marshal(result)
    if err!=nil||digest!=textDigest(string(raw)){return false,session.ErrTextBusy}
    return true,nil
}
