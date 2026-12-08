package identity

import (
    "os/user"
    "runtime"
    "strconv"
)

// Identity comes from the kernel peer UID, never an A2X request field.
func SystemAccess(p Principal)bool{
    if p.UID==0{return false}
    account,err:=user.LookupId(strconv.FormatUint(uint64(p.UID),10))
    if err!=nil||account.Username!=p.Username{return false}
    ids,err:=account.GroupIds();if err!=nil{return false}
    admin:="sudo";if runtime.GOOS=="darwin"{admin="admin"}
    for _,name:=range []string{admin,"agenux-access"}{
        group,err:=user.LookupGroup(name);if err!=nil{continue}
        for _,id:=range ids{if id==group.Gid{return true}}
    }
    return false
}

