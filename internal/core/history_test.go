package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "context"
    "encoding/json"
    "testing"
    "time"
)
func TestHistoryAuthorizedArchivedAndCursor(t *testing.T){
    s,owner:=terminalFixture(t);calls:=0
    s.nativeHistory=func(ctx context.Context,p identity.Principal,sid string,before *int)(adapter.HistoryPage,error){calls++;if p.ID!=owner.ID{t.Fatal("foreign reader")};return adapter.HistoryPage{Messages:[]adapter.HistoryMessage{{ID:"fixed",Role:"user",Text:"synthetic"}}},nil}
    peer,_:=connect(t,s,context.Background());c:=rpc(peer)
    if len(c.call(t,"session.history",map[string]any{})["error"])==0{t.Fatal("unauthenticated history")};authenticated(t,c,time.Now())
    sid,err:=s.sessions.Open(owner);if err!=nil{t.Fatal(err)};if s.sessions.Archive(owner,sid,true)!=nil{t.Fatal("archive")}
    if len(c.call(t,"session.history",map[string]any{"sessionId":sid})["error"])!=0{t.Fatal("archived history denied")}
    for _,cursor:=range []any{-1,1.5,"2"}{if len(c.call(t,"session.history",map[string]any{"sessionId":sid,"before":cursor})["error"])==0{t.Fatal("invalid cursor")}}
    foreign:=identity.Principal{ID:"eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee",Username:"other"};other,err:=s.sessions.Open(foreign);if err!=nil{t.Fatal(err)}
    if errorMessage(t,c.call(t,"session.history",map[string]any{"sessionId":other}))!="SESSION_NOT_FOUND"{t.Fatal("foreign history")}
    if calls!=1{t.Fatal("unauthorized worker call",calls)}
    var info struct{Methods []string};json.Unmarshal(c.call(t,"agent.info",map[string]any{})["result"],&info);found:=false;for _,m:=range info.Methods{found=found||m=="session.history"};if !found{t.Fatal("history not advertised")}
}
