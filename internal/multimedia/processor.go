// Package multimedia resolves deployment policy and converts only the files
// authorized for one invocation. It has no access to session storage or tokens.
package multimedia

import (
    "agenux-cli/internal/attachment"
    "context"
    "errors"
    "fmt"
    "slices"
    "strconv"
    "strings"
    "time"
    "unicode/utf8"
)

const (
    Native="native"
    Extract="extract"
    OCR="ocr"
    Transcribe="transcribe"
    maxText=64<<10
    maxPages=16
)

var ErrConversion=errors.New("media conversion failed")

// Modes is the effective capability list. InputMedia remains the outer allowlist.
// A failed native request is never retried with a different representation.
type Modes map[string]string

func Resolve(allowed []string,requested Modes,native func(string)bool)(Modes,error){
    modes:=Modes{}
    for kind:=range requested{
        if !slices.Contains(allowed,kind){return nil,fmt.Errorf("input mode outside InputMedia: %s",kind)}
    }
    for _,kind:=range allowed{
        if _,exists:=modes[kind];exists{return nil,attachment.ErrUnsupported}
        mode,explicit:=requested[kind]
        if !explicit{
            switch{
            case native(kind):mode=Native
            case kind=="application/pdf":mode=Extract
            case kind=="audio/wav":mode=Transcribe
            }
        }
        ok:=false
        switch mode{
        case Native:ok=native(kind)
        case Extract:ok=kind=="application/pdf"
        case OCR:ok=kind=="image/png"||kind=="image/jpeg"||kind=="application/pdf"
        case Transcribe:ok=kind=="audio/wav"
        }
        if !ok||mode!=Native&&!native("text/plain"){return nil,fmt.Errorf("%w: %s (%s)",attachment.ErrUnsupported,kind,mode)}
        modes[kind]=mode
    }
    return modes,nil
}

// Run is provided by the broker. Programs and arguments are fixed here, never
// interpreted as a shell command. Every step has a deadline and an output bound.
type Run func(context.Context,string,[]string,[]byte,int)([]byte,error)

func(m Modes)Programs()[]string{
    var names []string
    for kind,mode:=range m{
        switch mode{
        case OCR:
            if kind=="application/pdf"{names=append(names,"pdfinfo","pdftoppm")}
            names=append(names,"tesseract")
        case Extract:names=append(names,"pdfinfo","pdftotext")
        case Transcribe:names=append(names,"whisper-cli")
        }
    }
    slices.Sort(names)
    return slices.Compact(names)
}

func(m Modes)Prepare(ctx context.Context,files []attachment.File,run Run)([]attachment.File,error){
    if len(files)>attachment.MaxFiles{return nil,attachment.ErrLimit}
    out:=slices.Clone(files)
    total:=0
    for i,f:=range files{
        if err:=ctx.Err();err!=nil{return nil,err}
        total+=len(f.Data)
        if total>attachment.MaxTurnBytes||len(f.Data)>attachment.MaxBytes||f.Size!=len(f.Data)||attachment.Digest(f.Data)!=f.SHA256{return nil,attachment.ErrInvalid}
        mode:=m[f.MediaType]
        if mode==Native{
            if err:=attachment.Validate(f.MediaType,f.Data);err!=nil{return nil,err}
            continue
        }
        if mode==""||run==nil{return nil,attachment.ErrUnsupported}
        work,cancel:=context.WithTimeout(ctx,60*time.Second)
        data,err:=convert(work,f,mode,run)
        if err==nil{err=work.Err()}
        cancel()
        if err!=nil{return nil,err}
        if !validText(data){return nil,ErrConversion}
        data=append([]byte("["+mode+" from "+f.MediaType+"]\n"),data...)
        out[i].Data=data
        out[i].Size=len(data)
        out[i].SHA256=attachment.Digest(data)
        out[i].MediaType="text/plain"
    }
    return out,nil
}

func validText(b []byte)bool{
    return len(b)<=maxText&&utf8.Valid(b)&&!slices.Contains(b,byte(0))&&strings.TrimSpace(string(b))!=""
}

func convert(ctx context.Context,f attachment.File,mode string,run Run)([]byte,error){
    if err:=attachment.Validate(f.MediaType,f.Data);err!=nil{return nil,err}
    if mode==Transcribe{
        return run(ctx,"whisper-cli",[]string{"-m","/model.bin","-l","auto","-nt","-np","-t","2","-f","-"},f.Data,maxText)
    }
    recognize:=func(data []byte)([]byte,error){
        return run(ctx,"tesseract",[]string{"stdin","stdout","-l","eng"},data,maxText)
    }
    if f.MediaType!="application/pdf"{return recognize(f.Data)}
    info,err:=run(ctx,"pdfinfo",[]string{"-"},f.Data,maxText)
    if err!=nil{return nil,err}
    pages:=0
    for _,line:=range strings.Split(string(info),"\n"){
        if value,ok:=strings.CutPrefix(line,"Pages:");ok{
            if pages!=0{return nil,ErrConversion}
            pages,err=strconv.Atoi(strings.TrimSpace(value))
            if err!=nil||pages<1||pages>maxPages{return nil,attachment.ErrLimit}
        }
    }
    if pages<1{return nil,ErrConversion}
    if mode==Extract{
        return run(ctx,"pdftotext",[]string{"-f","1","-l",strconv.Itoa(pages),"-enc","UTF-8","-","-"},f.Data,maxText)
    }
    var out []byte
    for page:=1;page<=pages;page++{
        n:=strconv.Itoa(page)
        image,err:=run(ctx,"pdftoppm",[]string{"-f",n,"-l",n,"-singlefile","-scale-to","1800","-gray","-"},f.Data,4<<20)
        if err!=nil{return nil,err}
        data,err:=recognize(image);if err!=nil{return nil,err}
        if len(out)+len(data)+1>maxText{return nil,attachment.ErrLimit}
        out=append(append(out,data...),'\n')
    }
    return out,nil
}
