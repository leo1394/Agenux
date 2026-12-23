package core

import (
    "strings"
    "testing"
)

func TestPageSnapshot(t *testing.T){
    if s,e:=pageSnapshot(nil);s!=""||e!=nil{t.Fatal("optional")}
    valid:=`{"pane":"logs","environment":"dev","focusedService":"db","selectedServices":["db"],"logServices":[],"section":"io","truncated":true}`
    if s,e:=pageSnapshot([]byte(valid));e!=nil||!strings.Contains(s,`"logServices":[]`){t.Fatal(s,e)}
    modern:=`{"version":2,"page":"editor","selection":["b","a"],"focus":"a","related":[],"truncated":false}`
    if s,e:=pageSnapshot([]byte(modern));e!=nil||!strings.Contains(s,`"selection":["b","a"]`){t.Fatal(s,e)}
    for _,s:=range []string{`{"page":"x"}`,`{"version":true,"page":"x"}`,`{"page":"a","version":2,"pane":"b"}`,
        `{"version":2,"page":"x","selectedServices":[]}`,`{"version":2,"page":"x","selection":["a","a"]}`,`{"pane":"x","focus":"a"}`,
        `{"version":2,"page":"x","path":"a"}`,`{"version":3,"page":"x"}`,`{"version":2,"version":2,"page":"a"}`,`null`,`{}`,`[]`,`{"pane":"x","pane":"y"}`,`{"pane":"a b"}`,`{"pane":"x","logServices":null}`,
        `{"pane":"x","truncated":null}`,`{"pane":"x","selectedServices":["a","a"]}`,`{"pane":"x","text":"extra"}`,
        `{"pane":"`+strings.Repeat("x",65)+`"}`,`{"pane":"x"`+strings.Repeat(" ",8192)+`}`}{
        if _,e:=pageSnapshot([]byte(s));e!=ErrTextInput{t.Fatal("accepted invalid page",len(s))}
    }
}
