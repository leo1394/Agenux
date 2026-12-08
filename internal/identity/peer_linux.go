//go:build linux

package identity

import "syscall"

func PeerUID(fd int)(uint32,error){
    credential,err:=syscall.GetsockoptUcred(fd,syscall.SOL_SOCKET,syscall.SO_PEERCRED)
    if err!=nil{return 0,err}
    return credential.Uid,nil
}
