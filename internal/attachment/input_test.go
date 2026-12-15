package attachment

import (
    "bytes"
    "encoding/binary"
    "image"
    "image/jpeg"
    "image/png"
    "strings"
    "testing"
)

func TestFormatLimits(t *testing.T){
    img:=image.NewRGBA(image.Rect(0,0,4,4))
    var p,j bytes.Buffer
    if png.Encode(&p,img)!=nil||jpeg.Encode(&j,img,nil)!=nil{t.Fatal("fixture")}
    audio:=make([]byte,48)
    copy(audio,"RIFF");copy(audio[8:],"WAVEfmt ");copy(audio[36:],"data")
    for off,v:=range map[int]uint32{4:40,16:16,20:65537,24:16000,28:32000,32:1048578,40:4}{binary.LittleEndian.PutUint32(audio[off:],v)}
    for kind,data:=range map[string][]byte{"image/png":p.Bytes(),"image/jpeg":j.Bytes(),"audio/wav":audio,"application/pdf":[]byte("%PDF-1.4\n%%EOF"),"application/json":[]byte("{}"),"text/plain":[]byte("报告")}{
        if err:=Validate(kind,data);err!=nil{t.Fatal(kind,err)}
        if Validate(kind,[]byte{0xff,0})==nil{t.Fatal("accepted mismatch",kind)}
    }
    audio[40]=5
    if Validate("image/jpeg",p.Bytes())==nil||Validate("audio/wav",audio)==nil||Validate("text/plain",make([]byte,MaxBytes+1))!=ErrLimit{t.Fatal("bad input")}
}

func TestPartsRejectUntrustedReferences(t *testing.T){
    file:=Part{Type:"attachment",ID:strings.Repeat("a",32)}
    text:=Part{Type:"text",Text:"inspect"}
    for _,parts:=range [][]Part{nil,{file,file},{file,text},{text,text},{{Type:"attachment",ID:"../elsewhere"}},{{Type:"url",ID:file.ID}}}{
        if _,_,err:=Parse(parts);err==nil{t.Fatal("accepted invalid parts")}
    }
    if _,ids,err:=Parse([]Part{file});err!=nil||len(ids)!=1{t.Fatal(err)}
}
