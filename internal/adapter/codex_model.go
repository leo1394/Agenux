package adapter

import (
    "regexp"
    "strconv"
)

// This policy is opt-in on the administrator-owned execution profile. A model
// advertised by ChatGPT or another provider is not a Codex model candidate.
const FollowAstra="follow-astra"
const AstraBaseline="gpt-6.3-astra"
var astraName=regexp.MustCompile(`^gpt-([1-9][0-9]{0,3})(?:\.([1-9][0-9]{0,3}))?-astra$`)

type CodexSelection struct{Current,Selected string}
type codexModel struct{ID,Model string;Hidden bool}

func astraVersion(name string)int{
    parts:=astraName.FindStringSubmatch(name);if parts==nil{return -1}
    major,_:=strconv.Atoi(parts[1]);minor,_:=strconv.Atoi(parts[2])
    return major*10000+minor
}
func ValidAstra(name string)bool{return astraVersion(name)>=astraVersion(AstraBaseline)}
func NewerAstra(candidate,current string)bool{return ValidAstra(candidate)&&astraVersion(candidate)>astraVersion(current)}
func selectAstra(current string,rows []codexModel)string{
    if !ValidAstra(current){current=AstraBaseline}
    for _,row:=range rows{
        if row.Hidden||row.Model!=""&&row.Model!=row.ID{continue}
        if NewerAstra(row.ID,current){current=row.ID}
    }
    return current
}
func CodexModelArgs(model string,args []string)([]string,error){
    if !ValidAstra(model){return nil,ErrBinding}
    return append([]string{"--model",model},args...),nil
}
