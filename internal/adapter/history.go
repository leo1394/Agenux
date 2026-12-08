package adapter

import (
    "bytes"
    "encoding/json"
    "errors"
    "io"
    "unicode/utf8"
)

var ErrHistory=errors.New("INVALID_NATIVE_HISTORY")
type HistoryMessage struct{ID string `json:"id"`;Role string `json:"role"`;Text string `json:"text"`}
type HistoryPage struct{Messages []HistoryMessage `json:"messages"`;Next *int `json:"next"`}
type historyEntry struct{Type string `json:"type"`;ID string `json:"id"`;Parent string `json:"parentId"`;Message struct{Role string `json:"role"`;Content json.RawMessage `json:"content"`} `json:"message"`}
// Pi journals contain discarded branches. Only the last entry's ancestry is
// visible, including non-message leaves. Limits fail closed, never truncate a
// journal into a different active branch. A partial concurrent append is retryable.
func ReadPiHistory(reader io.Reader,before *int)(HistoryPage,error){
    empty:=HistoryPage{Messages:[]HistoryMessage{}}
    data,err:=io.ReadAll(io.LimitReader(reader,33554433));if err!=nil||len(data)>33554432||!utf8.Valid(data){return empty,ErrHistory}
    entries:=map[string]historyEntry{};leaf:=""
    for _,line:=range bytes.Split(bytes.TrimRight(data,"\r\n"),[]byte{'\n'}){
        if len(line)==0{continue};var entry historyEntry
        if json.Unmarshal(line,&entry)!=nil{return empty,ErrHistory};if entry.Type=="session"{continue}
        if entry.ID==""||len(entry.ID)>256||len(entry.Parent)>256||len(entries)>=100000{return empty,ErrHistory}
        if _,exists:=entries[entry.ID];exists{return empty,ErrHistory};entries[entry.ID]=entry;leaf=entry.ID
    }
    messages:=[]HistoryMessage{};seen:=map[string]bool{}
    for leaf!=""{
        entry,ok:=entries[leaf];if !ok{break};if seen[leaf]{return empty,ErrHistory};seen[leaf]=true
        if entry.Type=="message"&&(entry.Message.Role=="user"||entry.Message.Role=="assistant"){
            if bytes.Equal(bytes.TrimSpace(entry.Message.Content),[]byte("null")){return empty,ErrHistory}
            var text string
            if json.Unmarshal(entry.Message.Content,&text)!=nil{
                var parts []struct{Type string `json:"type"`;Text string `json:"text"`}
                if json.Unmarshal(entry.Message.Content,&parts)!=nil{return empty,ErrHistory}
                first:=true;for _,part:=range parts{if part.Type=="text"{if !first{text+="\n"};text+=part.Text;first=false}}
            }
            if text!=""{messages=append(messages,HistoryMessage{entry.ID,entry.Message.Role,text})}
        };leaf=entry.Parent
    }
    for i,j:=0,len(messages)-1;i<j;i,j=i+1,j-1{messages[i],messages[j]=messages[j],messages[i]}
    end:=len(messages);if before!=nil{end=*before};if end<0||end>len(messages){return empty,ErrHistory}
    start,size:=end,0
    for start>0&&end-start<40{
        encoded,_:=json.Marshal(messages[start-1]);if size+len(encoded)>3000000{if start==end{return empty,ErrHistory};break};size+=len(encoded);start--
    }
    result:=HistoryPage{Messages:messages[start:end]};if start>0{result.Next=&start};return result,nil
}
