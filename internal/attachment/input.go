// Package attachment defines provider-independent inputs. File names, paths,
// URLs and caller-supplied base64 are deliberately absent from message parts.
package attachment

import (
    "bytes"
    "crypto/sha256"
    "encoding/binary"
    "encoding/hex"
    "encoding/json"
    "errors"
    "image"
    _ "image/jpeg"
    _ "image/png"
    "regexp"
    "strings"
    "unicode/utf8"
)

const MaxBytes=4<<20
const MaxTurnBytes=8<<20
const MaxFiles=4
const Lifetime=86400
var ErrInvalid=errors.New("invalid attachment")
var ErrUnsupported=errors.New("unsupported media")
var ErrLimit=errors.New("attachment limit")
var ErrMissing=errors.New("attachment unavailable")
var ErrConflict=errors.New("attachment conflict")
var idPattern=regexp.MustCompile("^[A-Za-z0-9_-]{32}$")

type Metadata struct{
    ID string `json:"id"`
    MediaType string `json:"media_type"`
    Size int `json:"size"`
    SHA256 string `json:"sha256"`
    Expires int64 `json:"expires_at"`
}
type File struct{
    Metadata
    Data []byte `json:"-"`
}
type Part struct{
    Type string `json:"type"`
    Text string `json:"text,omitempty"`
    ID string `json:"id,omitempty"`
}

func Parse(parts []Part)(string,[]string,error){
    if len(parts)==0||len(parts)>MaxFiles+1{return "",nil,ErrInvalid}
    var text string
    var ids []string
    seen:=map[string]bool{}
    for i,p:=range parts{
        switch p.Type{
        case "text":
            if i!=0||p.ID!=""||strings.TrimSpace(p.Text)==""||len(p.Text)>65536||!utf8.ValidString(p.Text){return "",nil,ErrInvalid}
            text=p.Text
        case "attachment":
            if p.Text!=""||!idPattern.MatchString(p.ID)||seen[p.ID]||len(ids)>=MaxFiles{return "",nil,ErrInvalid}
            seen[p.ID]=true;ids=append(ids,p.ID)
        default:return "",nil,ErrInvalid
        }
    }
    return text,ids,nil
}

func Digest(data []byte)string{
    sum:=sha256.Sum256(data)
    return hex.EncodeToString(sum[:])
}

func Validate(kind string,data []byte)error{
    if len(data)==0{return ErrInvalid}
    if len(data)>MaxBytes{return ErrLimit}
    switch kind{
    case "text/plain","application/json":
        if len(data)>65536||!utf8.Valid(data)||bytes.IndexByte(data,0)>=0||kind=="application/json"&&!json.Valid(data){return ErrInvalid}
    case "image/jpeg","image/png":
        cfg,name,err:=image.DecodeConfig(bytes.NewReader(data))
        if err!=nil||"image/"+name!=kind||cfg.Width<1||cfg.Height<1||cfg.Width>8192||cfg.Height>8192||cfg.Width*cfg.Height>8000000{return ErrInvalid}
        if _,_,err=image.Decode(bytes.NewReader(data));err!=nil{return ErrInvalid}
    case "application/pdf":
        // Content parsing, if configured, runs only in the isolated converter.
        if !bytes.HasPrefix(data,[]byte("%PDF-"))||!bytes.HasSuffix(bytes.TrimSpace(data),[]byte("%%EOF")){return ErrInvalid}
    case "audio/wav":
        if !validWAV(data){return ErrInvalid}
    default:return ErrUnsupported
    }
    return nil
}

// Accept canonical 16-bit PCM WAV, mono or stereo, up to one minute.
func validWAV(b []byte)bool{
    if len(b)<=44||string(b[:4])!="RIFF"||string(b[8:16])!="WAVEfmt "||string(b[36:40])!="data"{return false}
    u16:=func(i int)int{return int(binary.LittleEndian.Uint16(b[i:]))}
    u32:=func(i int)int{return int(binary.LittleEndian.Uint32(b[i:]))}
    rate,channels:=u32(24),u16(22)
    return u32(4)==len(b)-8&&u32(16)==16&&u16(20)==1&&(channels==1||channels==2)&&rate>=8000&&rate<=48000&&
        u16(32)==channels*2&&u16(34)==16&&u32(28)==rate*channels*2&&u32(40)==len(b)-44&&u32(40)%u16(32)==0&&u32(40)<=60*u32(28)
}
