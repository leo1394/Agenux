package transport

import (
    "bytes"
    "encoding/json"
    "errors"
    "io"
    "strings"
    "sync"
    "testing"
)

func TestReaderPreservesIDsAndSplitFrames(t *testing.T) {
    input:=`{"jsonrpc":"2.0","id":9007199254740993,"method":"initialize"}`+"\n"+`{"jsonrpc":"2.0","id":"second","result":{}}`+"\n"
    r:=NewReader(&oneByteReader{input:strings.NewReader(input)})
    a,err:=r.Read();if err!=nil{t.Fatal(err)}
    if string(a["id"])!="9007199254740993"{t.Fatal("numeric ID rounded")}
    b,err:=r.Read();if err!=nil{t.Fatal(err)}
    if string(b["id"])!=`"second"`{t.Fatal("second frame lost")}
    if _,err=r.Read();err!=io.EOF{t.Fatal(err)}
}

type oneByteReader struct{input io.Reader}
func (r *oneByteReader) Read(p []byte)(int,error){return r.input.Read(p[:1])}

func TestReaderRejectsAndLatchesErrors(t *testing.T) {
    cases:=[]struct{input string;want error}{
        {`{"jsonrpc":"2.0"}`,ErrTruncatedFrame},
        {"{secret-provider-token}\n",ErrInvalidFrame},
        {"null\n",ErrInvalidFrame},
        {"[]\n",ErrInvalidFrame},
        {"{\"jsonrpc\":\"1.0\"}\n",ErrInvalidFrame},
        {"{\"jsonrpc\":\"2.0\",\"x\":\"\xff\"}\n",ErrInvalidFrame},
        {strings.Repeat("x",MaxFrameBytes+1)+"\n",ErrFrameTooLarge},
    }
    for _,c:=range cases {
        r:=NewReader(strings.NewReader(c.input))
        if _,err:=r.Read();!errors.Is(err,c.want){t.Fatalf("want %v, got %v",c.want,err)}
        if _,err:=r.Read();!errors.Is(err,c.want){t.Fatalf("failure not latched: %v",err)}
    }
}

func TestReaderByteBoundary(t *testing.T) {
    prefix:=`{"jsonrpc":"2.0","value":"`
    suffix:=`"}`
    frame:=prefix+strings.Repeat("x",MaxFrameBytes-len(prefix)-len(suffix))+suffix
    if _,err:=NewReader(strings.NewReader(frame+"\n")).Read();err!=nil{t.Fatal(err)}
    frame=prefix+strings.Repeat("界",MaxFrameBytes/3)+suffix
    if _,err:=NewReader(strings.NewReader(frame+"\n")).Read();err!=ErrFrameTooLarge{t.Fatal(err)}
}

func TestConcurrentWriterDoesNotInterleave(t *testing.T) {
    var output bytes.Buffer
    w:=NewWriter(&output)
    var group sync.WaitGroup
    for i:=0;i<32;i++ {
        group.Add(1)
        go func(id int){defer group.Done();frame,_:=json.Marshal(map[string]any{"jsonrpc":"2.0","id":id,"result":strings.Repeat("x",4096)});if err:=w.WriteFrame(frame);err!=nil{t.Error(err)}}(i)
    }
    group.Wait()
    r:=NewReader(&output);seen:=map[string]bool{}
    for i:=0;i<32;i++{packet,err:=r.Read();if err!=nil{t.Fatal(err)};id:=string(packet["id"]);if seen[id]{t.Fatal("duplicate ID")};seen[id]=true}
    if _,err:=r.Read();err!=io.EOF{t.Fatal(err)}
}

type shortWriter struct{calls int}
func (w *shortWriter) Write(p []byte)(int,error){w.calls++;return len(p)/2,nil}

func TestWriterRefusesAfterPartialFrame(t *testing.T) {
    sink:=&shortWriter{};w:=NewWriter(sink)
    frame:=[]byte(`{"jsonrpc":"2.0","result":{}}`)
    if err:=w.WriteFrame(frame);err!=io.ErrShortWrite{t.Fatal(err)}
    if err:=w.WriteFrame(frame);err!=io.ErrShortWrite{t.Fatal(err)}
    if sink.calls!=1{t.Fatal("appended after corrupt frame")}
}

func TestWriterRejectsBeforeWriting(t *testing.T) {
    var output bytes.Buffer;w:=NewWriter(&output)
    for _,frame:=range [][]byte{[]byte(`{"jsonrpc":"2.0"}`+"\n"),[]byte("secret"),bytes.Repeat([]byte("x"),MaxFrameBytes)}{
        if err:=w.WriteFrame(frame);err==nil{t.Fatal("accepted invalid frame")}
    }
    if output.Len()!=0{t.Fatal("invalid input reached transport")}
}
