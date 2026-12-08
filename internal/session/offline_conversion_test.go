package session

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/store"
    "os"
    "path/filepath"
    "testing"
)
// Invoked by the offline converter's synthetic integration test. Never opens
// source snapshots or real state; only copies the generated catalog to TempDir.
func TestOfflineCatalogFromConverter(t *testing.T){
    source:=os.Getenv("AGENUX_CONVERTED_CATALOG_FIXTURE");if source==""{t.Skip("offline synthetic conversion integration only")}
    raw,err:=os.ReadFile(source);if err!=nil{t.Fatal(err)};home:=t.TempDir();os.Chmod(home,0700)
    if err=os.WriteFile(filepath.Join(home,"go-sessions.json"),raw,0600);err!=nil{t.Fatal(err)}
    state,err:=store.OpenCandidate(home);if err!=nil{t.Fatal(err)};defer state.Close()
    repo,err:=New(state,"11111111-1111-4111-8111-111111111111");if err!=nil{t.Fatal(err)}
    owner:=identity.Principal{ID:"22222222-2222-4222-8222-222222222222",Username:"synthetic"}
    rows,err:=repo.List(owner);if err!=nil||len(rows)!=1||!rows[0].Archived||rows[0].ProjectID==""{t.Fatal("catalog semantics",err)}
    project,err:=repo.ProjectByID(owner,rows[0].ProjectID);if err!=nil||project.Name!="Example"||!project.Archived{t.Fatal("project semantics",err)}
    if _,err=repo.Usable(owner,rows[0].ID);err!=ErrArchived{t.Fatal("archive lost",err)}
    other:=owner;other.ID="aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa";if _,err=repo.Find(other,rows[0].ID);err!=ErrNotFound{t.Fatal("scope lost",err)}
}
