package main

import (
    "testing"
    "runtime"
)

func TestLocalIngressBindingSupportsPinnedLegacyAndProductionPaths(t *testing.T){
    root,login:=uint32(0),uint32(501);base:="/Library/Agenux/Run/";if runtime.GOOS=="linux"{base="/run/agenux/"}
    for _,name:=range []string{"default","opencode-main"}{
        suffix:="";if name!="default"{suffix="-"+name}
        for _,binding:=range []localIngressBinding{{1,name,"/usr/local/var/run/agenux-subsystem"+suffix+"/service.sock",&login},{2,name,base+name+"/public.sock",&root}}{
            if path,err:=ingressBindingPath(name,binding);err!=nil||path!=binding.Socket{t.Fatal(path,err)}
            changed:=binding;changed.Instance="other";if _,err:=ingressBindingPath(name,changed);err==nil{t.Fatal("cross-instance binding accepted")}
            changed=binding;changed.Socket="/tmp/untrusted.sock";if _,err:=ingressBindingPath(name,changed);err==nil{t.Fatal("arbitrary socket accepted")}
        }
    }
    for _,binding:=range []localIngressBinding{{2,"default",base+"default/public.sock",&login},{3,"default",base+"default/public.sock",&root},{2,"default",base+"default/public.sock",nil}}{
        if _,err:=ingressBindingPath("default",binding);err==nil{t.Fatal("invalid version or identity accepted")}
    }
    if _,err:=ingressBindingPath("../default",localIngressBinding{2,"../default","/Library/Agenux/Run/../default/public.sock",&root});err==nil{t.Fatal("path traversal accepted")}
}
