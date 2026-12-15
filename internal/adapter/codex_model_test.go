package adapter

import (
    "strings"
    "testing"
)

func TestAstraPolicy(t *testing.T){
    rows:=[]codexModel{{ID:"gpt-6.10-astra"},{ID:"gpt-6.9-astra"},{ID:"gpt-7-sol"},{ID:"gpt-8-astra-preview"},{ID:"gpt-7-astra",Hidden:true},{ID:"gpt-8-astra",Model:"foreign"}}
    if got:=selectAstra(AstraBaseline,rows);got!="gpt-6.10-astra"{t.Fatal(got)}
    if got:=selectAstra("gpt-7-astra",rows);got!="gpt-7-astra"{t.Fatal("downgrade",got)}
    if got:=selectAstra("",nil);got!=AstraBaseline{t.Fatal("baseline",got)}
    for _,bad:=range []string{"--last","gpt-6.2-astra","gpt-6.4-astra-2026-10-01","gpt-9.0-astra-preview"}{
        if _,err:=CodexModelArgs(bad,nil);err==nil{t.Fatal(bad)}
    }
}
func TestAstraNativeCatalog(t *testing.T){
    replies:=`{"id":1,"result":{}}
{"id":2,"result":{"data":[{"id":"gpt-6.3-astra"}],"nextCursor":"next"}}
{"id":3,"result":{"data":[{"id":"gpt-6.10-astra","model":"gpt-6.10-astra"}],"nextCursor":null}}
{"id":4,"result":{"model":"gpt-6.10-astra","modelProvider":"openai","thread":{"id":"10000000-0000-7000-8000-000000000001","cwd":"/work"}}}
{"id":5,"result":{}}
`
    var in strings.Builder
    var s CodexSelection
    if _,err:=StartCodexThread(&in,strings.NewReader(replies),"/work","session",&s);err!=nil||s.Selected!="gpt-6.10-astra"||!strings.Contains(in.String(),`"model":"gpt-6.10-astra"`){t.Fatal(s,err)}
    if _,err:=StartCodexThread(&in,strings.NewReader(strings.Replace(replies,"openai","other",1)),"/work","session",&s);err==nil{t.Fatal("provider mismatch")}
}
