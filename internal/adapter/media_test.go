package adapter

import (
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/session"
    "bytes"
    "testing"
)

func TestModelInputFormats(t *testing.T){
    turns:=[]session.TextTurn{{Input:"prior",Output:"ok",Status:"done",Attachments:[]string{"old"}},{Input:"inspect",Status:"running",Attachments:[]string{"ref"}}}
    for _,tc:=range []struct{agent,kind,marker string}{
        {"codex","image/png","input_image"},{"codex","application/pdf","input_file"},
        {"codex","image/jpeg","data:image/jpeg;base64,"},{"codex","application/json","input_text"},
        {"pi","text/plain","Attached text/plain"},
        {"opencode","application/json","Attached application/json"},{"pi","image/png","[Image 1]"},{"opencode","image/jpeg","[Image 1]"},
        {"codex","audio/wav","data:audio/wav;base64,"},{"claude-code","text/plain","Attached text/plain"},{"claude-code","image/jpeg",""},
    }{
        d:=Lookup(tc.agent)
        data:=[]byte("fixture")
        file:=attachment.File{Metadata:attachment.Metadata{ID:"ref",SHA256:attachment.Digest(data),Size:len(data),MediaType:tc.kind},Data:data}
        input,err:=d.PrepareInput(turns,[]attachment.File{file})
        if tc.marker==""{
            if err==nil||d.SupportsMedia(tc.kind){t.Fatal("unsupported input",tc)}
        }else if err!=nil||!bytes.Contains(input.History,[]byte(tc.marker))||bytes.Contains(input.History,[]byte("old")){t.Fatal("conversion",tc,err)}
    }
    if _,err:=Lookup("codex").PrepareInput(turns,nil);err==nil{t.Fatal("silently dropped missing input")}
}
