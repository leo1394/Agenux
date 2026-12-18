package consumerhttp

import (
    "encoding/base64"
    "slices"
    "strings"
    "testing"
)

func TestServiceTags(t *testing.T){
    tags,err:=parseServiceTags(" Tools_fast, CODE-1 , chat ")
    if err!=nil||!slices.Equal(tags,serviceTags{"chat","code-1","tools_fast"}){t.Fatal("tag normalization",err)}
    for _,invalid:=range []string{""," ","coding,","a,,b","x, X","*","team/b","9x","Key",strings.Repeat("x",64),strings.Repeat("a,",64)+"b"}{
        if _,e:=parseServiceTags(invalid);e==nil{t.Fatal("accepted invalid tags",invalid)}
    }
    if tags.socketKey("key")==(serviceTags{"chat"}).socketKey("key"){t.Fatal("private socket isolation")}
    for _,tc:=range []struct{a authorization;ok bool}{
        {authorization{},false},
        {authorization{tags:serviceTags{"code"}},false},
        {authorization{tags:serviceTags{"others","chat"}},true},
    }{
        if tc.a.permits(tags)!=tc.ok{t.Fatal("unexpected assignment",tc.a)}
    }
}

func TestServiceTagApplicationBoundary(t *testing.T){
    id:=base64.RawURLEncoding.EncodeToString(make([]byte,32))
    c:=claims{Tools:grantedTools{},Client:id,Tenant:"t",App:"a",Tags:serviceTags{"coding"}}
    cfg:=Config{}
    if cfg.allowsApplication(c){t.Fatal("direct mode widened")}
    cfg.tagPool=true
    if !cfg.allowsApplication(c){t.Fatal("tag-only client refused")}
    c.Managed=true
    if cfg.allowsApplication(c){t.Fatal("dynamic client bypassed tenant restrictions")}
    anonymous:=true
    c.App="console-"+id;c.Anonymous=&anonymous;c.Scope="session:read"
    cfg.ConsoleTenants=[]string{"t"}
    if !cfg.allowsApplication(c){t.Fatal("authorized anonymous application excluded")}
    c.Scope="session:read attachment:upload"
    if cfg.allowsApplication(c){t.Fatal("tag enlarged managed application privileges")}
    c.App="a";c.Scope="";cfg.ConsoleTenants=nil
    c.Managed=false
    cfg.Applications=map[string]Application{}
    if cfg.allowsApplication(c){t.Fatal("explicit empty allowlist bypassed")}
    cfg.Applications[id]=Application{"other","a"}
    if cfg.allowsApplication(c){t.Fatal("tenant mismatch")}
}
