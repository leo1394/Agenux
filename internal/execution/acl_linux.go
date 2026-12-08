//go:build linux

package execution

import "syscall"

func noExtendedACL(path string)bool{
    for _,name:=range []string{"system.posix_acl_access","system.posix_acl_default"}{
        _,err:=syscall.Getxattr(path,name,nil)
        if err!=syscall.ENODATA&&err!=syscall.ENOTSUP{return false}
    }
    return true
}
