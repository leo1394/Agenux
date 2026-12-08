package session

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/store"
    "os"
    "testing"
)
func TestProjectLifecycleScopeAndNameReuse(t *testing.T){
    home:=t.TempDir();os.Chmod(home,0700);state,e:=store.OpenCandidate(home);if e!=nil{t.Fatal(e)};defer state.Close()
    r,e:=New(state,"00000000-0000-4000-8000-000000000010");if e!=nil{t.Fatal(e)}
    p:=identity.Principal{ID:"00000000-0000-4000-8000-000000000011",Username:"a"};other:=p;other.ID="00000000-0000-4000-8000-000000000012"
    project,e:=r.ReserveProject(p," e\u0301 ");if e!=nil||project.Name!="é"{t.Fatal(project,e)}
    repeated,e:=r.ReserveProject(p,"é");if e!=nil||repeated.ID!=project.ID{t.Fatal("pending reconciliation changed ID",e)}
    if _,e=r.OpenProject(p,"é");e!=ErrProjectPending{t.Fatal(e)}
    if e=r.ReadyProject(other,project.ID);e!=ErrProject{t.Fatal(e)}
    if e=r.ReadyProject(p,project.ID);e!=nil{t.Fatal(e)}
    if _,e=r.ReserveProject(p,"é");e!=ErrProjectExists{t.Fatal(e)}
    sid,e:=r.OpenProject(p,"é");if e!=nil{t.Fatal(e)}
    if _,e=r.OpenProject(other,"é");e!=ErrProject{t.Fatal(e)}
    if e=r.ArchiveProject(p,project.ID,true);e!=nil{t.Fatal(e)}
    if _,e=r.Usable(p,sid);e!=ErrArchived{t.Fatal(e)}
    if _,e=r.OpenProject(p,"é");e!=ErrArchived{t.Fatal(e)}
    if e=r.Archive(p,sid,true);e!=nil{t.Fatal(e)}
    if e=r.DeleteProject(p,project.ID);e!=ErrProjectSessions{t.Fatal("archived session bypassed delete guard",e)}
    if e=r.Delete(p,sid);e!=nil{t.Fatal(e)}
    if e=r.DeleteProject(p,project.ID);e!=nil{t.Fatal(e)}
    next,e:=r.ReserveProject(p,"é");if e!=nil||next.ID==project.ID{t.Fatal("deleted directory reused",e)}
    if _,e=New(state,r.instanceID);e!=nil{t.Fatal("tombstone linkage corrupted",e)}
}
