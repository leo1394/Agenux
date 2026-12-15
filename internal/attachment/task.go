package attachment

import (
    "bytes"
    "encoding/base64"
    "encoding/binary"
)

// The existing delegated A2A wire contract uses bounded inline data, never
// consumer file IDs. Preserve the historical limits for persisted tasks.
const MaxEncodedTaskBytes=349528
func TaskMedia(kind string)bool{return kind=="image/png"||kind=="application/pdf"}

func ValidTaskMedia(kind,value string)bool{
    if value==""||len(value)>MaxEncodedTaskBytes{return false};data,err:=base64.StdEncoding.DecodeString(value);if err!=nil||len(data)>262144||base64.StdEncoding.EncodeToString(data)!=value{return false}
    if kind=="application/pdf"{return bytes.HasPrefix(data,[]byte("%PDF-"))}
    return kind=="image/png"&&len(data)>=33&&bytes.Equal(data[:8],[]byte{137,80,78,71,13,10,26,10})&&string(data[12:16])=="IHDR"&&binary.BigEndian.Uint32(data[16:20])>0&&binary.BigEndian.Uint32(data[20:24])>0&&uint64(binary.BigEndian.Uint32(data[16:20]))*uint64(binary.BigEndian.Uint32(data[20:24]))<=16000000
}
