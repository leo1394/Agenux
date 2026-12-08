package task

import (
    "bytes"
    "encoding/json"
    "io"
    "regexp"
    "strings"
    "unicode/utf8"
)
var dispatchID=regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
type Dispatch struct{
    DispatchID string `json:"dispatchId"`
    WorkPackageID string `json:"workPackageId"`
    WorkItemID *string `json:"workItemId,omitempty"`
    NodeRevision int `json:"nodeRevision"`
    EstimatedMinutes json.RawMessage `json:"estimatedMinutes"`
    EstimateBasis string `json:"estimateBasis"`
}
func ParseDispatch(raw json.RawMessage)(*Dispatch,error){
    if len(raw)==0{return nil,nil}
    var value Dispatch;decoder:=json.NewDecoder(bytes.NewReader(raw));decoder.DisallowUnknownFields()
    if decoder.Decode(&value)!=nil||decoder.Decode(new(any))!=io.EOF||!dispatchID.MatchString(value.DispatchID)||!dispatchID.MatchString(value.WorkPackageID)||value.WorkItemID!=nil&&!dispatchID.MatchString(*value.WorkItemID)||value.NodeRevision<1||value.NodeRevision>2147483647||!utf8.ValidString(value.EstimateBasis)||strings.TrimSpace(value.EstimateBasis)==""||strings.ContainsRune(value.EstimateBasis,0)||utf8.RuneCountInString(value.EstimateBasis)>512{return nil,ErrRequest}
    var minutes int
    if json.Unmarshal(value.EstimatedMinutes,&minutes)==nil&&minutes>=1&&minutes<=525600{value.EstimatedMinutes,_=json.Marshal(minutes);return &value,nil}
    var interval struct{Min int `json:"min"`;Max int `json:"max"`}
    decoder=json.NewDecoder(bytes.NewReader(value.EstimatedMinutes));decoder.DisallowUnknownFields()
    if decoder.Decode(&interval)!=nil||decoder.Decode(new(any))!=io.EOF||interval.Min<1||interval.Max>525600||interval.Min>interval.Max{return nil,ErrRequest}
    value.EstimatedMinutes,_=json.Marshal(interval);return &value,nil
}
func sameDispatch(a,b *Dispatch)bool{one,_:=json.Marshal(a);two,_:=json.Marshal(b);return bytes.Equal(one,two)}
