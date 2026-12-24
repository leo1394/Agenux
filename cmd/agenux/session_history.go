package main

import (
    "errors"
    "fmt"
    "io"
    "strings"
    "unicode"
)

type historyLine struct{Role,Text string}
type historyResult struct{Messages []historyLine;Next *int}

func printSessionHistory(out io.Writer,id string,call func(string,any,any)error)error{
    params:=map[string]any{"sessionId":id}
    pages:=[][]historyLine{}
    before,size:=100001,0
    for{
        var page historyResult
        if err:=call("session.history",params,&page);err!=nil{return fmt.Errorf("read history (requires session.history support): %w",err)}
        if page.Messages==nil{return errors.New("invalid session history")}
        for _,line:=range page.Messages{size+=len(line.Role)+len(line.Text)+64}
        if size>32<<20{return errors.New("session history exceeds 32 MiB")}
        pages=append(pages,page.Messages)
        if page.Next==nil||*page.Next==0{break}
        if len(page.Messages)==0||*page.Next<0||*page.Next>=before||len(pages)>=1024{return errors.New("invalid or excessive history pagination")}
        before=*page.Next;params["before"]=before
    }
    clean:=func(s string)string{return strings.Map(func(r rune)rune{
        if r!='\n'&&r!='\t'&&unicode.IsControl(r){return -1};return r
    },s)}
    for i:=len(pages)-1;i>=0;i--{
        for _,line:=range pages[i]{
            if _,err:=fmt.Fprintf(out,"[%s]\n%s\n\n",strings.Join(strings.Fields(clean(line.Role))," "),clean(line.Text));err!=nil{return err}
        }
    }
    return nil
}
