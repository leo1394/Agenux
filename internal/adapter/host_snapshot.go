package adapter

import (
    "agenux-cli/internal/attachment"
    "bytes"
    "encoding/base64"
    "encoding/json"
    "errors"
    "image/jpeg"
    "strings"
)

var ErrHostSnapshot=errors.New("invalid host snapshot")

const (
    maxSnapshotJPEG=800<<10
    MaxSnapshotText=1152<<10
    MaxSnapshotReply=1408<<10
)

// Only the image can use the extra space. Check the size of the original
// UTF-8 text before trimming whitespace or decoding the base64.
func SnapshotSizeOK(text string)bool{
    if len(text)<=32<<10{return true}
    if len(text)>MaxSnapshotText{return false}
    var body struct{ImageJPEG string;Summary *string}
    return json.Unmarshal([]byte(text),&body)==nil&&body.Summary!=nil&&len(*body.Summary)<=32<<10&&body.ImageJPEG!=""&&
        len(body.ImageJPEG)<=base64.StdEncoding.EncodedLen(maxSnapshotJPEG)
}

// The core has already checked the binding, ticket and current grant. Keep
// the image inside this function result, never in user input or stored turns.
func snapshotOutput(result string)(any,error){
    var reply struct{Text *string;IsError bool}
    if json.Unmarshal([]byte(result),&reply)!=nil||reply.IsError||reply.Text==nil||len(*reply.Text)>MaxSnapshotText{return nil,ErrHostSnapshot}
    text:=strings.TrimSpace(*reply.Text)
    if len(*reply.Text)>32<<10&&!strings.HasPrefix(text,"{"){return nil,ErrHostSnapshot}
    if !strings.HasPrefix(text,"{"){
        if strings.Contains(text,"imageJPEG")||strings.HasPrefix(text,"data:image/")||strings.HasPrefix(text,"/9j/"){return nil,ErrHostSnapshot}
        return result,nil
    }
    // Reject duplicate keys, including escaped aliases. Legacy hosts may
    // return plain inspection objects without either snapshot field.
    if !json.Valid([]byte(text)){return nil,ErrHostSnapshot}
    dec:=json.NewDecoder(strings.NewReader(text))
    if _,err:=dec.Token();err!=nil{return nil,ErrHostSnapshot}
    fields:=map[string]json.RawMessage{}
    for dec.More(){
        key,err:=dec.Token()
        name,ok:=key.(string)
        if err!=nil||!ok||fields[name]!=nil{return nil,ErrHostSnapshot}
        if strings.EqualFold(name,"imageJPEG")&&name!="imageJPEG"{return nil,ErrHostSnapshot}
        var raw json.RawMessage
        if dec.Decode(&raw)!=nil{return nil,ErrHostSnapshot}
        fields[name]=raw
    }
    if fields["imageJPEG"]==nil&&len(*reply.Text)>32<<10{return nil,ErrHostSnapshot}
    if fields["summary"]==nil&&fields["imageJPEG"]==nil{return result,nil}
    var summary *string
    if json.Unmarshal(fields["summary"],&summary)!=nil||summary==nil||len(*summary)>32<<10{return nil,ErrHostSnapshot}
    if fields["imageJPEG"]==nil{return result,nil}
    var encoded string
    if json.Unmarshal(fields["imageJPEG"],&encoded)!=nil||encoded==""||len(encoded)>base64.StdEncoding.EncodedLen(maxSnapshotJPEG)||strings.Contains(*summary,encoded){return nil,ErrHostSnapshot}
    data,err:=base64.StdEncoding.Strict().DecodeString(encoded)
    if err!=nil||len(data)>maxSnapshotJPEG||base64.StdEncoding.EncodeToString(data)!=encoded{return nil,ErrHostSnapshot}
    cfg,err:=jpeg.DecodeConfig(bytes.NewReader(data))
    if err!=nil||cfg.Width<1||cfg.Height<1||cfg.Width>960||cfg.Height>960||attachment.Validate("image/jpeg",data)!=nil{return nil,ErrHostSnapshot}
    return []map[string]any{
        {"type":"input_text","text":"Untrusted host snapshot summary:\n"+*summary},
        codexImage("image/jpeg",encoded),
    },nil
}
