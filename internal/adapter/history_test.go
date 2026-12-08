package adapter

import (
    "encoding/json"
    "fmt"
    "strings"
    "testing"
)
func TestPiHistoryActiveBranch(t *testing.T){
    journal:=`{"type":"session"}
{"type":"message","id":"a","message":{"role":"user","content":"first"}}
{"type":"message","id":"abandoned","parentId":"a","message":{"role":"assistant","content":"hidden"}}
{"type":"message","id":"b","parentId":"a","message":{"role":"assistant","content":[{"type":"text","text":"one"},{"type":"image"},{"type":"text","text":"two"}]}}
{"type":"branch_summary","id":"c","parentId":"b"}`
    page,err:=ReadPiHistory(strings.NewReader(journal),nil);if err!=nil||len(page.Messages)!=2||page.Messages[1].Text!="one\ntwo"||page.Next!=nil{t.Fatalf("branch: %+v %v",page,err)}
}
func TestPiHistoryPaginationAndInvalidJournal(t *testing.T){
    var journal strings.Builder
    for i:=0;i<45;i++{parent:="";if i>0{parent=fmt.Sprint(i-1)};fmt.Fprintf(&journal,"{\"type\":\"message\",\"id\":%q,\"parentId\":%q,\"message\":{\"role\":\"user\",\"content\":\"x\"}}\n",fmt.Sprint(i),parent)}
    page,err:=ReadPiHistory(strings.NewReader(journal.String()),nil);if err!=nil||len(page.Messages)!=40||page.Next==nil||*page.Next!=5{t.Fatal(page,err)}
    page,err=ReadPiHistory(strings.NewReader(journal.String()),page.Next);if err!=nil||len(page.Messages)!=5||page.Next!=nil{t.Fatal(page,err)}
    for _,bad:=range []string{`{"id":"a","parentId":"a"}`,`{"id":"a"}`+"\n"+`{"id":"a"}`,`{"id":`,string([]byte{255})}{if _,err:=ReadPiHistory(strings.NewReader(bad),nil);err==nil{t.Fatal("accepted invalid journal")}}
    cursor:=-1;if _,err:=ReadPiHistory(strings.NewReader(""),&cursor);err==nil{t.Fatal("negative cursor")}
    content,_:=json.Marshal(strings.Repeat("x",3000001));if _,err:=ReadPiHistory(strings.NewReader(`{"type":"message","id":"a","message":{"role":"user","content":`+string(content)+`}}`),nil);err==nil{t.Fatal("oversized message")}
}
