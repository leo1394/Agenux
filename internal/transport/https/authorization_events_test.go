package consumerhttp

import (
    "agenux-cli/internal/core"
    "agenux-cli/internal/identity"
    "context"
    "encoding/json"
    "net/http"
    "net/http/httptest"
    "sync/atomic"
    "testing"
    "time"
)

func TestAuthorizationHeartbeatBoundaries(t *testing.T){
    expiry:=time.Now().Unix()+300
    var state atomic.Int32
    var count atomic.Int32
    issuer:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        count.Add(1)
        c:=claims{Tools:grantedTools{},Active:true,Iss:"https://issuer.test",Aud:"resource",Sub:"owner",Client:"app",Tenant:"t",App:"app",Grant:"grant",TokenType:"DPoP",Scope:"session:read",Exp:expiry}
        c.Cnf.JKT="thumb"
        switch state.Load(){
        case 1:c.Exp++
        case 2:c.Active=false
        case 3:w.WriteHeader(503);return
        }
        json.NewEncoder(w).Encode(c)
    }))
    defer issuer.Close()
    instance,err:=core.ResolveInstance(identity.Consumer,"resource","pi");if err!=nil{t.Fatal(err)}
    f:=&authorizationFeed{}
    v:=&verifier{feed:f,instance:instance,client:*issuer.Client(),endpoint:issuer.URL,
        cfg:Config{Audience:"resource",Issuer:"https://issuer.test",Applications:map[string]Application{"app":{"t","app"}}}}
    ctx:=context.Background()
    a,err:=v.inspect(ctx,"original","session:read");if err!=nil{t.Fatal(err)}
    var l heartbeatLease
    event:=func(epoch string,cursor uint64,reset bool)bool{return f.apply(&authorizationEvent{epoch,cursor,&reset})}
    if !event("one",1,true)||!l.check(ctx,v,a,false){t.Fatal("reset")}
    if event("one",1,false)||!l.check(ctx,v,a,true)||count.Load()!=2{t.Fatal("idle cache miss")}
    if !l.check(ctx,v,a,false)||count.Load()!=3{t.Fatal("data used cached decision")}
    for _,change:=range []func()bool{
        func()bool{return event("one",2,false)},
        func()bool{return event("one",6,true)},
        func()bool{return event("one",1,true)},
        func()bool{return event("two",1,true)},
        func()bool{return event("two",1,true)},
        func()bool{return f.apply(nil)},
    }{
        old:=count.Load()
        if !change()||!l.check(ctx,v,a,true)||count.Load()!=old+1{t.Fatal("stale generation")}
    }
    state.Store(3)
    if l.check(ctx,v,a,true){t.Fatal("unavailable fallback allowed")}
    state.Store(0)
    event("two",9,true)
    if !l.check(ctx,v,a,false){t.Fatal("reconnect")}
    f.last=time.Now().Add(-2*time.Second)
    state.Store(1)
    if l.check(ctx,v,a,true){t.Fatal("extended token or stale heartbeat")}
    state.Store(0)
    event("two",9,false)
    if !l.check(ctx,v,a,false){t.Fatal("live check")}
    state.Store(2)
    l.until=time.Now().Add(-time.Second)
    if l.check(ctx,v,a,true){t.Fatal("expired lease")}
}

func TestAuthorizationFeedProtocol(t *testing.T){
    var step atomic.Int32
    issuer:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        user,secret,ok:=r.BasicAuth()
        if !ok||user!="aud"||secret!="fixture"||r.Method!="POST"||r.URL.Path!="/private/internal/v1/authorization-events"||r.FormValue("token")!=""{
            t.Error("private endpoint contract");w.WriteHeader(400);return
        }
        switch step.Add(1){
        case 1:
            if len(r.PostForm)!=0{t.Error("unexpected cursor")}
            w.Write([]byte(`{"epoch":"e","cursor":1,"reset":true}`))
        case 2:
            if r.PostForm.Get("epoch")!="e"||r.PostForm.Get("cursor")!="1"{t.Error("did not resume")}
            w.Write([]byte(`{"epoch":"e","cursor":2,"reset":false}`))
        case 3:w.Write([]byte(`{"epoch":"e","cursor":2}`))
        case 4:w.WriteHeader(503)
        case 5:w.Write([]byte(`{"epoch":"","cursor":0,"reset":true}`))
        }
    }))
    defer issuer.Close()
    v:=&verifier{feed:&authorizationFeed{},client:*issuer.Client(),authorizeEndpoint:issuer.URL+"/private/internal/v1/authorize",cfg:Config{Audience:"aud",Secret:"fixture"}}
    for i:=range 5{
        e:=v.poll(context.Background())
        if (e!=nil)!=(i<2){t.Fatal("event validation",i)}
        v.feed.apply(e)
        if _,live:=v.feed.snapshot();live!=(i<2){t.Fatal("stale feed",i)}
    }
}

func TestInvalidationDuringIntrospection(t *testing.T){
    expiry:=time.Now().Unix()+300
    started,release:=make(chan struct{}),make(chan struct{})
    var calls atomic.Int32
    issuer:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
        n:=calls.Add(1)
        c:=claims{Tools:grantedTools{},Active:n<=2,Iss:"https://issuer.test",Aud:"resource",Sub:"owner",Client:"app",Tenant:"t",App:"app",Grant:"grant",TokenType:"DPoP",Scope:"session:read",Exp:expiry}
        c.Cnf.JKT="thumb"
        if n==2{close(started);select{case <-release:case <-r.Context().Done():return}}
        json.NewEncoder(w).Encode(c)
    }))
    defer issuer.Close()
    instance,err:=core.ResolveInstance(identity.Consumer,"resource","pi");if err!=nil{t.Fatal(err)}
    f:=&authorizationFeed{}
    v:=&verifier{feed:f,instance:instance,client:*issuer.Client(),endpoint:issuer.URL,
        cfg:Config{Audience:"resource",Issuer:"https://issuer.test",Applications:map[string]Application{"app":{"t","app"}}}}
    ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
    a,err:=v.inspect(ctx,"original","session:read");if err!=nil{t.Fatal(err)}
    reset:=false
    f.apply(&authorizationEvent{"one",1,&reset})
    done:=make(chan bool,1)
    var l heartbeatLease
    go func(){done<-l.check(ctx,v,a,false)}()
    select{case <-started:case <-ctx.Done():t.Fatal("no in-flight check")}
    f.apply(&authorizationEvent{"one",2,&reset})
    if v.current(ctx,a){t.Fatal("joined old decision")}
    close(release)
    if <-done||!l.until.IsZero(){t.Fatal("stale response restored lease")}
}
