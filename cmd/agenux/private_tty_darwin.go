//go:build darwin

package main

import (
    "syscall"
    "unsafe"
)
func privateTermios(fd uintptr)(syscall.Termios,error){
    var state syscall.Termios
    _,_,errno:=syscall.Syscall(syscall.SYS_IOCTL,fd,syscall.TIOCGETA,uintptr(unsafe.Pointer(&state)))
    if errno!=0{return state,errno};return state,nil
}
func setPrivateTermios(fd uintptr,state *syscall.Termios)error{
    _,_,errno:=syscall.Syscall(syscall.SYS_IOCTL,fd,syscall.TIOCSETA,uintptr(unsafe.Pointer(state)))
    if errno!=0{return errno};return nil
}
