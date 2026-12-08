// Package transport provides bounded JSON-line framing for the candidate Go core.
// It does not authenticate messages or dispatch business methods.
package transport

import (
    "bufio"
    "bytes"
    "encoding/json"
    "errors"
    "io"
    "sync"
    "unicode/utf8"
)

const MaxFrameBytes = 1048576

var (
    ErrFrameTooLarge = errors.New("A2X frame exceeds byte limit")
    ErrTruncatedFrame = errors.New("truncated A2X frame")
    ErrInvalidFrame = errors.New("invalid A2X JSON-RPC frame")
)

// Reader is single-consumer. A framing failure is terminal: a caller cannot
// recover by treating the remaining bytes of a rejected frame as a new request.
type Reader struct {
    input *bufio.Reader
    failed error
}

func NewReader(input io.Reader) *Reader {
    return &Reader{input:bufio.NewReaderSize(input,4096)}
}

func (r *Reader) Read() (map[string]json.RawMessage,error) {
    if r.failed!=nil{return nil,r.failed}
    var line []byte
    for {
        part,err:=r.input.ReadSlice('\n')
        size:=len(part)
        if size>0&&part[size-1]=='\n'{size--}
        if len(line)+size>MaxFrameBytes{r.failed=ErrFrameTooLarge;return nil,r.failed}
        line=append(line,part[:size]...)
        if err==bufio.ErrBufferFull{continue}
        if err!=nil {
            if err==io.EOF&&len(line)>0{err=ErrTruncatedFrame}
            r.failed=err
            return nil,err
        }
        packet,err:=decode(line)
        if err!=nil{r.failed=err}
        return packet,err
    }
}

func decode(line []byte) (map[string]json.RawMessage,error) {
    if !utf8.Valid(line){return nil,ErrInvalidFrame}
    var packet map[string]json.RawMessage
    if json.Unmarshal(line,&packet)!=nil||packet==nil{return nil,ErrInvalidFrame}
    var version string
    if json.Unmarshal(packet["jsonrpc"],&version)!=nil||version!="2.0"{return nil,ErrInvalidFrame}
    return packet,nil
}

// Writer serializes complete frames without a background/unbounded queue.
// The connection owner must set write deadlines on network transports. After a
// partial write it must close that connection; this writer refuses further use.
type Writer struct {
    output io.Writer
    mu sync.Mutex
    failed error
}

func NewWriter(output io.Writer) *Writer {return &Writer{output:output}}

// WriteFrame validates before writing. The limit includes the trailing newline,
// matching the old server's outbound budget. Invalid/oversize input writes zero
// bytes. The caller owns frame and must not mutate it during this call.
func (w *Writer) WriteFrame(frame []byte) error {
    if len(frame)+1>MaxFrameBytes{return ErrFrameTooLarge}
    if bytes.ContainsRune(frame,'\n'){return ErrInvalidFrame}
    if _,err:=decode(frame);err!=nil{return err}
    w.mu.Lock();defer w.mu.Unlock()
    if w.failed!=nil{return w.failed}
    data:=make([]byte,len(frame)+1)
    copy(data,frame);data[len(frame)]='\n'
    n,err:=w.output.Write(data)
    if err==nil&&n!=len(data){err=io.ErrShortWrite}
    if err!=nil{w.failed=err}
    return err
}
