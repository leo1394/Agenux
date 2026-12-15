package task

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/store"
    "time"
    "strings"
    "unicode/utf8"
)

// NativeGrant never contains a credential or its digest. Only explicit native
// grants can open an interactive session, including after a profile change.
type NativeGrant struct{
    ID,Owner,Profile string
    Slots int
    Expires int64
}

func(l *Ledger)BindNative(p identity.Principal,id,credential string)(NativeGrant,error){
    var result NativeGrant
    err:=l.state.Update(func(tx *store.Tx)error{
        d,err:=l.load(tx);if err!=nil{return err}
        g,err:=l.authorize(&d,p,id,credential);if err!=nil||!g.Native{return ErrDenied}
        result=NativeGrant{g.ID,g.Principal,g.Profile,g.Slots,g.Expires}
        return nil
    })
    return result,err
}

func(l *Ledger)CheckNative(g NativeGrant)error{
    if !l.native[g.Profile]||!l.now().Before(time.UnixMilli(g.Expires)){return ErrDenied}
    return l.state.Update(func(tx *store.Tx)error{
        d,err:=l.load(tx);if err!=nil{return err}
        if l.liveNative(&d,g){return nil}
        return ErrDenied
    })
}

func(l *Ledger)validBinding(g Grant,t Task)bool{
    if !g.Native{return !l.native[t.Profile]&&t.NativeSession==""&&t.NativeRun==""}
    return l.native[t.Profile]&&identity.ValidPrincipalID(t.NativeSession)&&t.ContextID==t.NativeSession&&
        (t.NativeRun==""||identity.ValidPrincipalID(t.NativeRun))&&t.AttemptID!=""&&
        t.State!="queued"&&t.State!="input"&&len(t.Messages)==0&&t.SubmissionHash==digest(t.Text)
}

func(l *Ledger)liveNative(d *document,g NativeGrant)bool{
    if !l.native[g.Profile]||l.now().UnixMilli()>=g.Expires{return false}
    for _,row:=range d.Grants{
        if row.Native&&!row.Revoked&&row.ID==g.ID&&row.Principal==g.Owner&&row.Profile==g.Profile&&row.Expires==g.Expires&&row.Slots==g.Slots{return true}
    }
    return false
}

// The authenticated session owns admission. Persist both transitions atomically
// so a fixed worker can never claim a native operation or replay its effects.
func(l *Ledger)BeginNative(g NativeGrant,sid,run,key,text string,dispatch *Dispatch,available bool)(Task,bool,error){
    if !identity.ValidPrincipalID(sid)||run!=""&&!identity.ValidPrincipalID(run)||key==""||utf16Length(key)>200||!utf8.ValidString(key)||
        strings.TrimSpace(text)==""||utf16Length(text)>65536||!utf8.ValidString(text){return Task{},false,ErrRequest}
    var result Task
    created:=false
    err:=l.change(func(d *document)error{
        if !l.liveNative(d,g){return ErrDenied}
        slots,active:=0,0
        for _,t:=range d.Tasks{
            if t.GrantID==g.ID&&t.Key==key{
                if t.NativeSession!=sid||t.NativeRun!=run||t.Text!=text||!sameDispatch(t.Dispatch,dispatch){return ErrConflict}
                result=t;return nil
            }
            // A canceled run may still be shutting down. Do not give it new work.
            if run!=""&&t.GrantID==g.ID&&t.NativeRun==run&&t.State!="completed"{available=false}
            if t.State!="working"{continue}
            active++
            if t.GrantID==g.ID{slots++;if t.NativeSession==sid{available=false}}
        }
        if !available||slots>=g.Slots||active>=8||len(d.Tasks)>=512{return ErrLimit}
        id,err:=uuid();if err!=nil{return err}
        attempt,err:=uuid();if err!=nil{return err}
        result=Task{ID:id,NativeSession:sid,NativeRun:run,ContextID:sid,GrantID:g.ID,Principal:g.Owner,Profile:g.Profile,Key:key,Text:text,SubmissionHash:digest(text),Dispatch:dispatch,Created:l.now().UnixMilli()}
        if err=l.event(d,&result,"queued","");err!=nil{return err}
        result.AttemptID=attempt
        if err=l.event(d,&result,"working","");err!=nil{return err}
        if !validTask(result){return ErrRequest}
        d.Tasks=append(d.Tasks,result);created=true;return nil
    })
    if err!=nil{return Task{},false,err}
    return result,created,nil
}

func(l *Ledger)NativeTask(g NativeGrant,id string)(Task,map[string]any,error){
    var t Task;var view map[string]any
    err:=l.state.Update(func(tx *store.Tx)error{
        d,err:=l.load(tx);if err!=nil{return err}
        if !l.liveNative(&d,g){return ErrDenied}
        for _,row:=range d.Tasks{
            if row.ID==id&&row.GrantID==g.ID&&row.NativeSession!=""{t=row;view=l.view(d,t);return nil}
        }
        return ErrUnavailable
    })
    return t,view,err
}
