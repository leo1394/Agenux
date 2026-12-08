//go:build darwin

package identity

import (
    "syscall"
    "unsafe"
    "errors"
)

func PeerUID(fd int)(uint32,error){
    var credential struct{Version uint32;UID uint32;Groups int16;Pad uint16;GIDs [16]uint32}
    size:=uint32(unsafe.Sizeof(credential))
    _,_,errno:=syscall.Syscall6(syscall.SYS_GETSOCKOPT,uintptr(fd),0,1,uintptr(unsafe.Pointer(&credential)),uintptr(unsafe.Pointer(&size)),0)
    if errno!=0{return 0,errno}
    if credential.Version!=0||size<12{return 0,errors.New("unsupported peer credentials")}
    return credential.UID,nil
}
