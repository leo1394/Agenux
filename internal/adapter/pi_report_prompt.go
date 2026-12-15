package adapter

import (
    "encoding/json"
    "strings"
)

func PiReportPrompt(text string,dispatch json.RawMessage,documents,encodedImages []string)([]byte,error){
    if len(dispatch)>0{text="Dispatch context (time estimate is advisory): "+string(dispatch)+"\n\n"+text}
    prompt:="Prepare a text report for this request.\n"+strings.Join(append([]string{text},documents...),"\n");if len(prompt)>524288{return nil,ErrNative}
    images:=make([]TurnImage,0,len(encodedImages))
    for _,raw:=range encodedImages{images=append(images,TurnImage{Type:"image",MIME:"image/png",Data:raw})}
    raw,err:=json.Marshal(map[string]any{"type":"prompt","message":prompt,"images":images});return append(raw,'\n'),err
}
