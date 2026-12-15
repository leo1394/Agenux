package core

import (
    "strings"
    "testing"
    "unicode/utf8"
)

func TestLargeDelta(t *testing.T){
    input:=strings.Repeat("中",40000)
    parts:=appendChunks(nil,input)
    if strings.Join(parts,"")!=input{t.Fatal("delta lost")}
    for _,s:=range parts{if !utf8.ValidString(s) || len(s)>8192{t.Fatal("invalid chunk")}}
}
