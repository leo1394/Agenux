package task

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/store"
)

// Delegated reads require the same live grant credential as submission. Owning
// a principal does not let a delegated caller read another grant's tasks.
func (l *Ledger) DelegatedGet(p identity.Principal,gid,credential,id string)(Task,error){
    var result Task
    err:=l.state.Update(func(tx *store.Tx)error{
        d,err:=l.load(tx);if err!=nil{return err};if _,err=l.authorize(&d,p,gid,credential);err!=nil{return err}
        for _,t:=range d.Tasks{if t.ID==id&&t.GrantID==gid&&t.Principal==p.ID{result=t;return nil}};return ErrUnavailable
    });return result,err
}
func (l *Ledger) DelegatedEvents(p identity.Principal,gid,credential,id string,after uint64,limit int)([]Event,error){
    if after>9007199254740991||limit<1||limit>100{return nil,ErrRequest}
    task,err:=l.DelegatedGet(p,gid,credential,id);if err!=nil{return nil,err}
    result:=[]Event{};for _,event:=range task.Events{if event.Seq>after{result=append(result,event);if len(result)==limit{break}}};return result,nil
}
func (l *Ledger) Cancel(p identity.Principal,id string)error{
    if !validOwner(p){return ErrUnavailable}
    return l.change(func(d *document)error{
        for i:=range d.Tasks{t:=&d.Tasks[i];if t.ID!=id||t.Principal!=p.ID{continue}
            if t.State!="queued"&&t.State!="working"&&t.State!="auth"&&t.State!="input"{return nil}
            effect:="none";if t.State=="working"{effect="unknown"};t.Failure=reason("UNKNOWN",t.AttemptID,effect)
            return l.event(d,t,"canceled","CANCELED")
        };return ErrUnavailable
    })
}
// AttemptActive is a worker-only liveness check, never an authorization API.
// Expiration is evaluated here even if no further scheduling occurs.
func (l *Ledger) AttemptActive(id,attempt string)(bool,error){
    active:=false
    err:=l.state.Update(func(tx *store.Tx)error{
        d,err:=l.load(tx);if err!=nil{return err}
        for i:=range d.Tasks{t:=&d.Tasks[i];if t.ID!=id||t.AttemptID!=attempt||t.State!="working"{continue}
            for _,g:=range d.Grants{if g.ID==t.GrantID{
                if g.Revoked||g.Expires<=l.now().UnixMilli(){code:="GRANT_EXPIRED";if g.Revoked{code="GRANT_REVOKED"};if err=l.cancelGrant(&d,g.ID,code);err!=nil{return err};return save(tx,d)}
                active=true;return nil
            }}
        };return nil
    });return active,err
}
