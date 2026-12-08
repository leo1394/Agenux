package core

import (
    "context"
    "encoding/json"
    "testing"
    "time"
)

func TestArchiveProtocolBlocksLiveDetachedAndSelectedArchivedSession(t *testing.T){
    s,_:=terminalFixture(t);peer,_:=connect(t,s,context.Background());c:=rpc(peer);authenticated(t,c,time.Now())
    var selected struct{SessionID string};json.Unmarshal(c.call(t,"session.open",map[string]any{})["result"],&selected)
    args:=map[string]any{"sessionId":selected.SessionID,"mode":"view","cols":80,"rows":24}
    response:=c.call(t,"terminal.open",args);var attached struct{AttachmentID string};json.Unmarshal(response["result"],&attached)
    if attached.AttachmentID==""{t.Fatal(string(response["error"]))}
    c.call(t,"terminal.detach",map[string]any{"sessionId":selected.SessionID,"attachmentId":attached.AttachmentID})
    if got:=errorMessage(t,c.call(t,"session.archive",map[string]any{"sessionId":selected.SessionID}));got!="Session busy"{t.Fatal(got)}
    c.call(t,"session.stop",map[string]any{"sessionId":selected.SessionID})
    response=c.call(t,"session.archive",map[string]any{"sessionId":selected.SessionID});if len(response["error"])>0{t.Fatal(string(response["error"]))}
    if got:=errorMessage(t,c.call(t,"session.resume",map[string]any{"sessionId":selected.SessionID}));got!="Workspace archived"{t.Fatal(got)}
    // The current selection was cleared, so a direct open cannot resurrect it.
    if got:=errorMessage(t,c.call(t,"terminal.open",args));got!="SESSION_NOT_FOUND"{t.Fatal(got)}
    for _,archived:=range []bool{false,true}{
        var list struct{Sessions []map[string]any};response=c.call(t,"session.list",map[string]any{"archived":archived});json.Unmarshal(response["result"],&list)
        expected:=0;if archived{expected=1};if len(list.Sessions)!=expected{t.Fatal(archived,list)}
    }
    for _,bad:=range []any{nil,"true",1}{if got:=errorMessage(t,c.call(t,"session.archive",map[string]any{"sessionId":selected.SessionID,"archived":bad}));got!="INVALID_ARCHIVE_PARAMS"{t.Fatal(got)}}
    response=c.call(t,"session.archive",map[string]any{"sessionId":selected.SessionID,"archived":false});if len(response["error"])>0{t.Fatal(string(response["error"]))}
    response=c.call(t,"session.resume",map[string]any{"sessionId":selected.SessionID});if len(response["error"])>0{t.Fatal(string(response["error"]))}
    response=c.call(t,"terminal.open",args);if len(response["error"])>0{t.Fatal(string(response["error"]))}
}
