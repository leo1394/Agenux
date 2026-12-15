package multimedia

import (
    "agenux-cli/internal/attachment"
    "bytes"
    "context"
    "encoding/binary"
    "errors"
    "image"
    "image/png"
    "slices"
    "strings"
    "testing"
)

func sample(kind string,data []byte)attachment.File{
    return attachment.File{Metadata:attachment.Metadata{MediaType:kind,Size:len(data),SHA256:attachment.Digest(data),ID:kind},Data:data}
}

func TestPolicyAndConversion(t *testing.T){
    native:=func(kind string)bool{return kind=="text/plain"||kind=="image/png"}
    kinds:=[]string{"application/pdf","audio/wav","image/png"}
    modes,err:=Resolve(kinds,nil,native)
    if err!=nil||modes[kinds[0]]!=Extract||modes[kinds[1]]!=Transcribe||modes[kinds[2]]!=Native{t.Fatal(modes,err)}
    if !slices.Equal(modes.Programs(),[]string{"pdfinfo","pdftotext","whisper-cli"}){t.Fatal(modes.Programs())}
    for _,invalid:=range []Modes{{"image/jpeg":OCR},{"audio/wav":Native},{"image/png":Transcribe},{"application/pdf":"auto"},{"application/pdf":""}}{
        if _,err=Resolve(kinds,invalid,native);err==nil{t.Fatal("accepted",invalid)}
    }
    wav:=make([]byte,48)
    copy(wav,"RIFF");copy(wav[8:],"WAVEfmt ");copy(wav[36:],"data")
    for offset,n:=range map[int]uint32{4:40,16:16,20:65537,24:16000,28:32000,32:1048578,40:4}{binary.LittleEndian.PutUint32(wav[offset:],n)}
    var imageData bytes.Buffer
    if err=png.Encode(&imageData,image.NewRGBA(image.Rect(0,0,4,4)));err!=nil{t.Fatal(err)}
    files:=[]attachment.File{sample(kinds[0],[]byte("%PDF-1.4\n%%EOF")),sample(kinds[1],wav),sample(kinds[2],imageData.Bytes())}
    var calls []string
    run:=func(ctx context.Context,name string,args []string,data []byte,limit int)([]byte,error){
        if _,ok:=ctx.Deadline();!ok||len(data)==0||limit<=0{t.Fatal("unbounded converter")}
        calls=append(calls,name)
        switch name{
        case "pdfinfo":return []byte("Pages: 2\n"),nil
        case "pdftotext":return []byte("document"),nil
        case "pdftoppm":return []byte("raster"),nil
        case "whisper-cli":return []byte("speech"),nil
        case "tesseract":return []byte("reading"),nil
        }
        return nil,ErrConversion
    }
    out,err:=modes.Prepare(context.Background(),files,run)
    if err!=nil||len(out)!=3||!strings.Contains(string(out[0].Data),"document")||!strings.Contains(string(out[1].Data),"speech")||!bytes.Equal(out[2].Data,imageData.Bytes()){t.Fatal("conversion",err)}
    for i,f:=range out{
        if f.ID!=files[i].ID||f.SHA256!=attachment.Digest(f.Data)||files[i].MediaType!=kinds[i]{t.Fatal("binding changed")}
    }
    modes,err=Resolve(kinds,Modes{"application/pdf":OCR,"image/png":OCR},native);if err!=nil{t.Fatal(err)}
    calls=nil
    out,err=modes.Prepare(context.Background(),files,run)
    if err!=nil||strings.Count(string(out[0].Data),"reading")!=2||!strings.Contains(string(out[2].Data),"reading")||
        !slices.Equal(calls,[]string{"pdfinfo","pdftoppm","tesseract","pdftoppm","tesseract","whisper-cli","tesseract"}){t.Fatal(calls,err)}
}

func TestNoSilentFallback(t *testing.T){
    modes:=Modes{"application/pdf":Extract}
    files:=[]attachment.File{sample("application/pdf",[]byte("%PDF-1.4\n%%EOF"))}
    for _,result:=range []string{""," ",strings.Repeat("a",65537),"x\x00y","\xff","failure","too many pages"}{
        run:=func(_ context.Context,name string,_ []string,_ []byte,_ int)([]byte,error){
            if name=="pdfinfo"{
                if result=="too many pages"{return []byte("Pages: 17"),nil}
                return []byte("Pages: 1"),nil
            }
            if name!="pdftotext"{t.Fatal("unexpected fallback",name)}
            if result=="failure"{return nil,ErrConversion}
            return []byte(result),nil
        }
        if out,err:=modes.Prepare(context.Background(),files,run);err==nil||out!=nil{t.Fatal("unexpected conversion")}
    }
    ctx,cancel:=context.WithCancel(context.Background());cancel()
    if _,err:=modes.Prepare(ctx,files,nil);!errors.Is(err,context.Canceled){t.Fatal(err)}
    ctx,cancel=context.WithCancel(context.Background())
    defer cancel()
    if out,err:=modes.Prepare(ctx,files,func(_ context.Context,name string,_ []string,_ []byte,_ int)([]byte,error){
        if name=="pdfinfo"{return []byte("Pages: 1"),nil}
        cancel()
        return []byte("late result"),nil
    });out!=nil||!errors.Is(err,context.Canceled){t.Fatal("cancelled output accepted",err)}
    files[0].Data[0]='!'
    if _,err:=modes.Prepare(context.Background(),files,nil);err!=attachment.ErrInvalid{t.Fatal("changed input",err)}
}
