package main

import (
    "strings"
    "testing"
)

func TestSessionHistoryPages(t *testing.T){
    var out strings.Builder
    cursor:=1
    call:=func(method string,args,reply any)error{
        params:=args.(map[string]any)
        if method!="session.history"||params["sessionId"]!="id"{t.Fatal(method,params)}
        page:=reply.(*historyResult)
        if params["before"]==nil{page.Next=&cursor;page.Messages=[]historyLine{{"assistant","answer\x1b"}}}else{
            if params["before"]!=1{t.Fatal(params)}
            page.Messages=[]historyLine{{"user","问题"}}
        }
        return nil
    }
    if err:=printSessionHistory(&out,"id",call);err!=nil||out.String()!="[user]\n问题\n\n[assistant]\nanswer\n\n"{t.Fatal(err,out.String())}
    if printSessionHistory(&out,"id",func(_ string,_ any,v any)error{*v.(*historyResult)=historyResult{[]historyLine{{"user","x"}},&cursor};return nil})==nil{t.Fatal("repeated cursor")}
}
