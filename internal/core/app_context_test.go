package core

import (
    "strings"
    "testing"
)

func TestPageSnapshot(t *testing.T){
    if s,e:=pageSnapshot(nil);s!=""||e!=nil{t.Fatal("optional")}
    valid:=`{"pane":"logs","environment":"dev","focusedService":"db","selectedServices":["db"],"logServices":[],"section":"io","truncated":true}`
    if s,e:=pageSnapshot([]byte(valid));e!=nil||!strings.Contains(s,`"logServices":[]`){t.Fatal(s,e)}
    for _,s:=range []string{`null`,`{}`,`[]`,`{"pane":"x","pane":"y"}`,`{"pane":"a b"}`,`{"pane":"x","logServices":null}`,
        `{"pane":"x","truncated":null}`,`{"pane":"x","selectedServices":["a","a"]}`,`{"pane":"x","text":"extra"}`,
        `{"pane":"`+strings.Repeat("x",65)+`"}`,`{"pane":"x"`+strings.Repeat(" ",8192)+`}`}{
        if _,e:=pageSnapshot([]byte(s));e!=ErrTextInput{t.Fatal("accepted invalid page",len(s))}
    }
}
