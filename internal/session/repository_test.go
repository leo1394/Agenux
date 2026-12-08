package session

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/store"
    "os"
    "testing"
)
func TestOwnerScopePersistsAndForeignMatchesUnknown(t *testing.T){
    home:=t.TempDir();os.Chmod(home,0700);state,err:=store.OpenCandidate(home);if err!=nil{t.Fatal(err)};defer state.Close()
    instance:="00000000-0000-4000-8000-000000000010"
    repo,err:=New(state,instance);if err!=nil{t.Fatal(err)}
    a:=identity.Principal{ID:"00000000-0000-4000-8000-000000000011",Username:"a"}
    b:=identity.Principal{ID:"00000000-0000-4000-8000-000000000012",Username:"b"}
    id,err:=repo.Open(a);if err!=nil{t.Fatal(err)}
    for _,target:=range []string{id,"00000000-0000-4000-8000-000000000099","../foreign"}{
        if _,err=repo.Find(b,target);err!=ErrNotFound{t.Fatal("foreign find",err)}
        if err=repo.Rename(b,target,"new");err!=ErrNotFound{t.Fatal("foreign rename",err)}
        if err=repo.Delete(b,target);err!=ErrNotFound{t.Fatal("foreign delete",err)}
    }
    if rows,err:=repo.List(b);err!=nil||len(rows)!=0{t.Fatal("foreign list",rows,err)}
    if err=repo.Rename(a,id,"renamed");err!=nil{t.Fatal(err)}
    state.Close();state,err=store.OpenCandidate(home);if err!=nil{t.Fatal(err)};defer state.Close()
    repo,err=New(state,instance);if err!=nil{t.Fatal(err)}
    if row,err:=repo.Find(a,id);err!=nil||row.Name!="renamed"{t.Fatal("lost persisted metadata",err)}
    if _,err=New(state,"00000000-0000-4000-8000-000000000020");err!=ErrState{t.Fatal("wrong instance accepted",err)}
    if err=repo.Delete(a,id);err!=nil{t.Fatal(err)}
    if _,err=repo.Find(a,id);err!=ErrNotFound{t.Fatal("deleted session visible")}
    if err=state.Update(func(tx *store.Tx)error{d,err:=repo.load(tx);if err!=nil{return err};if len(d.Sessions)!=1||!d.Sessions[0].Deleted{t.Fatal("tombstone missing")};return nil});err!=nil{t.Fatal(err)}
}

func TestArchiveUpgradeAndNormalizedRename(t *testing.T){
    home:=t.TempDir();os.Chmod(home,0700);state,err:=store.OpenCandidate(home);if err!=nil{t.Fatal(err)};defer state.Close()
    instance:="00000000-0000-4000-8000-000000000010"
    p:=identity.Principal{ID:"00000000-0000-4000-8000-000000000011",Username:"a"}
    id:="00000000-0000-4000-8000-000000000012"
    legacy:=[]byte(`{"version":1,"instanceId":"`+instance+`","sessions":[{"id":"`+id+`","principalId":"`+p.ID+`","name":"old"}]}`)
    if err=state.Update(func(tx *store.Tx)error{return tx.Write("go-sessions.json",legacy)});err!=nil{t.Fatal(err)}
    repo,err:=New(state,instance);if err!=nil{t.Fatal(err)}
    if err=repo.Rename(p,id," e\u0301 ");err!=nil{t.Fatal(err)}
    if row,err:=repo.Find(p,id);err!=nil||row.Name!="é"{t.Fatal(row,err)}
    for _,name:=range []string{".hidden","a/b","a\\b"}{if err=repo.Rename(p,id,name);err!=ErrInvalidName{t.Fatal(name,err)}}
    foreign:=p;foreign.ID="00000000-0000-4000-8000-000000000099"
    if err=repo.Archive(foreign,id,true);err!=ErrNotFound{t.Fatal(err)}
    if err=repo.Archive(p,id,true);err!=nil{t.Fatal(err)}
    repo,err=New(state,instance);if err!=nil{t.Fatal(err)}
    if _,err=repo.Usable(p,id);err!=ErrArchived{t.Fatal(err)}
    if row,err:=repo.Find(p,id);err!=nil||!row.Archived{t.Fatal(row,err)}
    if err=repo.Archive(p,id,false);err!=nil{t.Fatal(err)}
    if _,err=repo.Usable(p,id);err!=nil{t.Fatal(err)}
    if err=repo.Archive(p,id,true);err!=nil{t.Fatal(err)}
    if err=repo.Delete(p,id);err!=nil{t.Fatal(err)}
    if err=state.Update(func(tx *store.Tx)error{d,err:=repo.load(tx);if err==nil&&(d.Version!=3||!d.Sessions[0].Deleted||!d.Sessions[0].Archived){t.Fatal("migration lost tombstone/archive")};return err});err!=nil{t.Fatal(err)}
}
func TestPreparedSessionIsNeverPublishedBeforeBinding(t *testing.T){
    home:=t.TempDir();os.Chmod(home,0700);state,err:=store.OpenCandidate(home);if err!=nil{t.Fatal(err)};defer state.Close();repo,err:=New(state,"00000000-0000-4000-8000-000000000010");if err!=nil{t.Fatal(err)};owner:=identity.Principal{ID:"00000000-0000-4000-8000-000000000011",Username:"fixture"}
    if _,err=repo.OpenPrepared(owner,func(tx *store.Tx,id string)error{if err:=tx.Write("binding-"+id,[]byte("fixture"));err!=nil{return err};return ErrState});err!=ErrState{t.Fatal(err)}
    if rows,err:=repo.List(owner);err!=nil||len(rows)!=0{t.Fatal("failed binding published session",err)}
    id,err:=repo.OpenPrepared(owner,func(tx *store.Tx,id string)error{return tx.Write("binding-"+id,[]byte("fixture"))});if err!=nil{t.Fatal(err)}
    if err=state.Update(func(tx *store.Tx)error{raw,err:=tx.Read("binding-"+id,64,0600);if string(raw)!="fixture"{t.Fatal("missing binding")};return err});err!=nil{t.Fatal(err)}
}
