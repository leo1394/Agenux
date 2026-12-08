package main

import (
    "errors"
    "fmt"
    "io"
    "os"
    "path/filepath"
    "strconv"
    "syscall"
)

// Status inspects metadata only. It never opens the key or prints a setup code.
func mfaStatusFor(c nativeAgentContext,out io.Writer)error{
    if c.account==nil{return errors.New("MFA account unavailable")}
    uid,err:=strconv.ParseUint(c.account.Uid,10,32);if err!=nil{return err}
    registered:=false
    home,err:=os.Lstat(c.home)
    if err==nil{
        stat,ok:=home.Sys().(*syscall.Stat_t)
        if !ok||!home.IsDir()||home.Mode().Perm()!=0700||stat.Uid!=uint32(uid){return errors.New("Unsafe MFA directory")}
        key,e:=os.Lstat(filepath.Join(c.home,"mfa.key"))
        if e==nil{
            stat,ok:=key.Sys().(*syscall.Stat_t)
            if !ok||!key.Mode().IsRegular()||stat.Nlink!=1||stat.Uid!=uint32(uid)||(key.Mode().Perm()!=0400&&key.Mode().Perm()!=0600)||key.Size()!=20{return errors.New("Unsafe MFA key")}
            registered=true
        }else if !os.IsNotExist(e){return e}
    }else if !os.IsNotExist(err){return err}
    _,err=fmt.Fprintf(out,"Registered: %t\nEnabled: %t\n",registered,c.config!=nil&&c.config.MFA);return err
}
func mfaStatus(out io.Writer)error{
    name:=os.Getenv("AGENUX_INSTANCE");if name==""{name="default"}
    c,err:=managementContext(hostManagementReader(),name);if err!=nil{return err};return mfaStatusFor(c,out)
}
