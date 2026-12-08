package main

import "bytes"

// Unknown baseline: never forward remote input-mode changes. This preserves
// the old local client's conservative policy; it is not enhanced-mode support.
type localModes struct{buffer []byte;utf8 int}
func (m *localModes) feed(data []byte)[]byte{
    m.buffer=append(m.buffer,data...);out:=[]byte{}
    for len(m.buffer)>0{
        b:=m.buffer[0]
        if b!=27{
            if m.utf8==0&&b==155{m.buffer=append([]byte{27,'['},m.buffer[1:]...);continue}
            if m.utf8>0&&b>=128&&b<=191{m.utf8--}else{m.utf8=0;if b>=194&&b<=223{m.utf8=1}else if b>=224&&b<=239{m.utf8=2}else if b>=240&&b<=244{m.utf8=3}}
            out=append(out,b);m.buffer=m.buffer[1:];continue
        }
        if len(m.buffer)<2{break}
        if m.buffer[1]=='['{
            end:=-1;for i:=2;i<len(m.buffer);i++{if m.buffer[i]>=64&&m.buffer[i]<=126{end=i;break}}
            if end<0{if len(m.buffer)>4096{m.buffer=nil};break}
            seq:=m.buffer[:end+1];m.buffer=m.buffer[end+1:]
            if len(seq)>3&&bytes.ContainsRune([]byte("?><=!"),rune(seq[2]))&&bytes.ContainsRune([]byte("hlsrump"),rune(seq[end])){continue}
            out=append(out,seq...);continue
        }
        if bytes.ContainsRune([]byte("]P^_"),rune(m.buffer[1])){
            end:=-1;for i:=2;i<len(m.buffer);i++{if m.buffer[i]==7{end=i+1;break};if i+1<len(m.buffer)&&m.buffer[i]==27&&m.buffer[i+1]=='\\'{end=i+2;break}}
            if end<0{if len(m.buffer)>1048576{m.buffer=nil};break};out=append(out,m.buffer[:end]...);m.buffer=m.buffer[end:];continue
        }
        if !bytes.ContainsRune([]byte("=>c"),rune(m.buffer[1])){out=append(out,m.buffer[:2]...)};m.buffer=m.buffer[2:]
    };return out
}
