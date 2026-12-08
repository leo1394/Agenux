package adapter

import (
    "context"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "testing"
    "time"
    "agenux-cli/internal/session"
)
func TestImportScopeExpiryIdempotenceTombstoneAndMutation(t *testing.T){
    state,repo,owner,_:=fixture(t);data:=[]byte("{\"type\":\"session\",\"id\":\"old\",\"cwd\":\"/old\"}\n");hash:=sha256.Sum256(data);source:=HistorySource{ID:"snapshot",Principal:owner.ID,Instance:"00000000-0000-4000-8000-000000000001",Type:"pi",State:"snapshot",Root:"/fixture",File:"journal",SHA256:hex.EncodeToString(hash[:])};profile:=Profile{Type:"pi",Executable:"/opt/node",PiEntry:"/opt/pi.js",Bridge:"/opt/bridge.ts",DataRoot:"/data",Environment:[]string{"HOME=/home"}};count:=0;changed:=false
    operation:=func(_ context.Context,s HistorySource,publish bool)(string,error){if changed{return "",ErrHistoryBusy};if e:=ValidateSnapshot(s,data);e!=nil{return "",e};if publish{count++;return "pi.jsonl",nil};return "",nil}
    makeImporter:=func()*Imports{value,e:=NewImports(state,repo,source.Instance,"pi",[]HistorySource{source},map[string]Profile{owner.ID:profile},operation);if e!=nil{t.Fatal(e)};value.now=func()time.Time{return time.UnixMilli(1796000000000)};return value};a:=makeImporter();rows,e:=a.Discover(context.Background(),owner);if e!=nil||len(rows)!=1||!rows[0].Importable{t.Fatal(rows,e)};token:=rows[0].CandidateID
    other:=owner;other.ID="00000000-0000-4000-8000-000000000009";if rows,e:=a.Discover(context.Background(),other);e!=nil||len(rows)!=0{t.Fatal("scope")};if _,e=a.Import(context.Background(),other,token);e!=session.ErrNotFound{t.Fatal(e)}
    b:=makeImporter();result,e:=b.Import(context.Background(),owner,token);if e!=nil||result.Reused||count!=1{t.Fatal(result,e,count)};again,e:=b.Import(context.Background(),owner,token);if e!=nil||again.SessionID!=result.SessionID||!again.Reused||count!=1{t.Fatal("duplicate",e)}
    if e=repo.Delete(owner,result.SessionID);e!=nil{t.Fatal(e)};if _,e=b.Import(context.Background(),owner,token);e!=ErrImportDeleted{t.Fatal("tombstone",e)};changed=true;if _,e=b.Import(context.Background(),owner,token);e!=ErrHistoryBusy{t.Fatal("source changed",e)}
    b.now=func()time.Time{return time.UnixMilli(1796000300001)};if _,e=b.Import(context.Background(),owner,token);e!=session.ErrNotFound{t.Fatal("expiry",e)}
}
func TestCloneHistoryRejectsUnsafeOpenCodePartsAndRebindsPi(t *testing.T){
    sid:="00000000-0000-4000-8000-000000000001";raw:=[]byte(`{"type":"session","id":"old","cwd":"/old"}`);copy,native,e:=CloneHistory("pi",raw,"seed",sid,"/new");if e!=nil||native!="pi.jsonl"{t.Fatal(e)};var header map[string]any;if json.Unmarshal(copy,&header)!=nil||header["id"]!=sid||header["cwd"]!="/new"{t.Fatal("Pi binding")}
    export:=map[string]any{"info":map[string]any{"id":"ses_old","version":"1.19.6"},"messages":[]any{map[string]any{"info":map[string]any{"id":"msg_old","sessionID":"ses_old","role":"user"},"parts":[]any{map[string]any{"id":"prt_old","sessionID":"ses_old","messageID":"msg_old","type":"text","text":"fixed"}}}}};data,_:=json.Marshal(export);if _,native,e=CloneHistory("opencode",data,"seed",sid,"/new");e!=nil||!nativeID.MatchString(native){t.Fatal(e)}
    row:=export["messages"].([]any)[0].(map[string]any);row["parts"].([]any)[0].(map[string]any)["type"]="file";data,_=json.Marshal(export);if _,_,e=CloneHistory("opencode",data,"seed",sid,"/new");e!=ErrImportUnsupported{t.Fatal("file reference accepted",e)}
}
