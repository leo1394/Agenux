// Opt-in comparison only. See docs/terminal-viewport-v1.md for the isolated
// module and native library setup. Not part of any product binary.
package engines

import (
    "bytes"
    "io"
    "strings"
    "testing"

    "charm.land/cvt"
    "go.mitchellh.com/libghostty"
)

type engine struct{
    io.Writer
    resize func(int,int)
    text func()string
}

func create(t testing.TB,name string,cols,rows int)engine{
    if name=="cvt"{
        vt:=cvt.NewEmulator(cols,rows)
        vt.SetScrollbackSize(100000)
        return engine{vt,vt.Resize,vt.String}
    }
    vt,err:=libghostty.NewTerminal(libghostty.WithSize(uint16(cols),uint16(rows)),libghostty.WithMaxScrollbackBytes(64<<20))
    if err!=nil{t.Fatal(err)}
    t.Cleanup(func(){vt.Close()})
    f,err:=libghostty.NewFormatter(vt,libghostty.WithFormatterFormat(libghostty.FormatterFormatPlain),libghostty.WithFormatterTrim(true))
    if err!=nil{t.Fatal(err)}
    t.Cleanup(func(){f.Close()})
    return engine{vt,func(x,y int){if err:=vt.Resize(uint16(x),uint16(y),8,16);err!=nil{t.Fatal(err)}},
        func()string{out,err:=f.FormatString();if err!=nil{t.Fatal(err)};return out}}
}

func TestEngines(t *testing.T){
    for _,name:=range []string{"cvt","ghostty"}{
        t.Run(name,func(t *testing.T){
            e:=create(t,name,18,6)
            feed:=func(data string){for _,c:=range []byte(data){if _,err:=e.Write([]byte{c});err!=nil{t.Fatal(err)}}}
            feed("123456789012345678softwrap\r\n中文🌍\r\n\x1b[31mred\x1b[0m")
            feed("\x1b[?1049h\x1b[Hredraw\x1b[2J\x1b[Hfull")
            if !strings.Contains(e.text(),"full")||strings.Contains(e.text(),"redraw"){t.Fatal("alternate screen")}
            feed("\x1b[?1049l")
            e.resize(12,9);e.resize(25,8)
            text:=strings.ReplaceAll(strings.ReplaceAll(e.text(),"\n",""),"\r","")
            for _,word:=range []string{"中文🌍","red","softwrap"}{if !strings.Contains(text,word){t.Errorf("lost %s in %q",word,text)}}
            if strings.Contains(text,"full"){t.Error("alternate screen leaked")}
        })
    }
}

func BenchmarkEngines(b *testing.B){
    for _,name:=range []string{"cvt","ghostty"}{
        b.Run(name,func(b *testing.B){
            e:=create(b,name,80,24)
            chunk:=bytes.Repeat([]byte("\x1b[32mexample output\x1b[0m 中文\r\n"),100)
            b.SetBytes(int64(len(chunk)));b.ReportAllocs();b.ResetTimer()
            for i:=0;i<b.N;i++{if _,err:=e.Write(chunk);err!=nil{b.Fatal(err)}}
        })
    }
}
