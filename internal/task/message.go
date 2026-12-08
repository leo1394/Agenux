package task

import (
    "bytes"
    "encoding/base64"
    "encoding/binary"
    "encoding/json"
    "errors"
    "strings"
    "unicode/utf8"
)
var ErrA2AInput=errors.New("A2A -32602 Invalid user message")
var ErrA2AContent=errors.New("A2A -32005 Unsupported content type")
var ErrA2ANotFound=errors.New("A2A -32001 Task not found")
var ErrA2ATerminal=errors.New("A2A -32004 Task is terminal")
var ErrA2ACancel=errors.New("A2A -32002 Task cannot be canceled")
var ErrA2APush=errors.New("A2A -32003 Push disabled")
var ErrA2AMethod=errors.New("A2A -32601 Unknown method")
type Message struct{
    MessageID string `json:"messageId"`
    ContextID string `json:"contextId,omitempty"`
    TaskID string `json:"taskId,omitempty"`
    Role string `json:"role"`
    Parts []map[string]json.RawMessage `json:"parts"`
    Metadata map[string]json.RawMessage `json:"metadata,omitempty"`
    Extensions json.RawMessage `json:"extensions,omitempty"`
    ReferenceTaskIDs json.RawMessage `json:"referenceTaskIds,omitempty"`
}
func messageString(part map[string]json.RawMessage,key string)(string,bool){raw,exists:=part[key];var value string;if !exists||string(raw)=="null"||json.Unmarshal(raw,&value)!=nil{return "",false};return value,true}
func utf16Length(s string)int{n:=0;for _,c:=range s{n++;if c>65535{n++}};return n}
func validMedia(kind,value string)bool{
    if value==""||len(value)>349528{return false};data,err:=base64.StdEncoding.DecodeString(value);if err!=nil||len(data)>262144||base64.StdEncoding.EncodeToString(data)!=value{return false}
    if kind=="application/pdf"{return bytes.HasPrefix(data,[]byte("%PDF-"))}
    return kind=="image/png"&&len(data)>=33&&bytes.Equal(data[:8],[]byte{137,80,78,71,13,10,26,10})&&string(data[12:16])=="IHDR"&&binary.BigEndian.Uint32(data[16:20])>0&&binary.BigEndian.Uint32(data[20:24])>0&&uint64(binary.BigEndian.Uint32(data[16:20]))*uint64(binary.BigEndian.Uint32(data[20:24]))<=16000000
}
func parseMessage(raw json.RawMessage,media map[string]bool)(Message,string,*Dispatch,error){
    var m Message;if len(raw)>524288||json.Unmarshal(raw,&m)!=nil||m.Role!="ROLE_USER"||m.MessageID==""||len(m.MessageID)>512||len(m.Parts)==0||len(m.Parts)>256{return m,"",nil,ErrA2AInput}
    text:=[]string{};totalMedia:=0
    for i,part:=range m.Parts{
        count:=0;for _,key:=range []string{"text","data","raw","url"}{if _,ok:=part[key];ok{count++}};if count!=1{return m,"",nil,ErrA2AInput}
        if raw,ok:=part["text"];ok{var value string;if json.Unmarshal(raw,&value)!=nil||string(raw)=="null"{return m,"",nil,ErrA2AInput};text=append(text,value)
        }else if raw,ok:=part["data"];ok{if !json.Valid(raw){return m,"",nil,ErrA2AInput};var compact bytes.Buffer;json.Compact(&compact,raw);text=append(text,compact.String())
        }else{
            kind,_:=messageString(part,"mediaType");value,ok:=messageString(part,"raw");if !ok{return m,"",nil,ErrA2AContent}
            if media[kind]{totalMedia+=len(value);if !validMedia(kind,value)||totalMedia>349528{return m,"",nil,ErrA2AInput};text=append(text,"[Attached "+kind+"]")
            }else if strings.HasPrefix(kind,"text/")||kind=="application/json"{data,err:=base64.StdEncoding.DecodeString(value);if err!=nil||!utf8.Valid(data){return m,"",nil,ErrA2AInput};text=append(text,string(data))
            }else{return m,"",nil,ErrA2AContent}
        }
        kept:=map[string]json.RawMessage{};for _,key:=range []string{"text","data","raw","url","mediaType","filename","metadata"}{if raw,ok:=part[key];ok{kept[key]=raw}};m.Parts[i]=kept
    }
    joined:=strings.Join(text,"\n");if utf16Length(joined)>65536||strings.TrimSpace(joined)==""{return m,"",nil,ErrA2AInput}
    dispatch,err:=ParseDispatch(m.Metadata["a2x.dispatchContext"]);if err!=nil{return m,"",nil,ErrA2AInput}
    if dispatch!=nil{delete(m.Metadata,"a2x.dispatchContext");if len(m.Metadata)==0{m.Metadata=nil}}
    return m,joined,dispatch,nil
}

// ValidMedia checks the bounded inline format; it never reads files or URLs.
func ValidMedia(kind,value string)bool{return validMedia(kind,value)}
