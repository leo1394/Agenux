package main

import (
    "agenux-cli/internal/identity"
    "errors"
    "io"
)

func systemPrincipalAccess(p ingressPrincipal)bool{return identity.SystemAccess(p)}

var principalAccess=systemPrincipalAccess

type authorizedReader struct{
    source io.Reader
    allowed func()bool
}
func (r authorizedReader)Read(buffer []byte)(int,error){
    n,err:=r.source.Read(buffer)
    if n>0&&!r.allowed(){return 0,errors.New("Agenux access revoked")}
    return n,err
}
