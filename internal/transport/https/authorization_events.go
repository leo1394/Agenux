package consumerhttp

import (
    "agenux-cli/internal/consumerstats"
    "context"
    "encoding/json"
    "io"
    "net/http"
    "net/url"
    "strconv"
    "strings"
    "sync"
    "time"
)

// One audience-authenticated feed per resource server. No grant, token,
// tool list or positive decision is stored in the shared feed.
type authorizationFeed struct{
    mu sync.Mutex
    epoch string
    cursor uint64
    generation uint64
    last time.Time
}

type authorizationEvent struct{
    Epoch string
    Cursor uint64
    Reset *bool
}

func(f *authorizationFeed)snapshot()(uint64,bool){
    if f==nil{return 0,false}
    f.mu.Lock();defer f.mu.Unlock()
    return f.generation,!f.last.IsZero()&&time.Since(f.last)<1250*time.Millisecond
}

func(f *authorizationFeed)apply(next *authorizationEvent)bool{
    f.mu.Lock();defer f.mu.Unlock()
    if next==nil{
        if f.last.IsZero(){return false}
        f.last=time.Time{}
        f.epoch,f.cursor="",0
    }else{
        changed:=f.last.IsZero()||time.Since(f.last)>=1250*time.Millisecond||
            *next.Reset||next.Epoch!=f.epoch||next.Cursor!=f.cursor
        f.epoch,f.cursor,f.last=next.Epoch,next.Cursor,time.Now()
        if !changed{return false}
    }
    f.generation++
    consumerstats.AuthResets.Add(1)
    return true
}

func(v *verifier)poll(ctx context.Context)*authorizationEvent{
    f:=v.feed
    form:=url.Values{}
    f.mu.Lock()
    if f.epoch!=""{
        form.Set("epoch",f.epoch)
        form.Set("cursor",strconv.FormatUint(f.cursor,10))
    }
    f.mu.Unlock()
    return v.fetchEvent(ctx,form)
}

func(v *verifier)fetchEvent(ctx context.Context,form url.Values)*authorizationEvent{
    endpoint:=strings.TrimSuffix(v.authorizeEndpoint,"/authorize")+"/authorization-events"
    req,err:=http.NewRequestWithContext(ctx,"POST",endpoint,strings.NewReader(form.Encode()))
    if err!=nil{return nil}
    if v.cfg.Route==nil{req.SetBasicAuth(v.cfg.Audience,v.cfg.Secret)}
    req.Header.Set("Content-Type","application/x-www-form-urlencoded")
    req.Header.Set("Cache-Control","no-store")
    resp,err:=v.client.Do(req)
    if err!=nil{return nil}
    defer resp.Body.Close()
    if resp.StatusCode!=http.StatusOK{return nil}
    raw,err:=io.ReadAll(io.LimitReader(resp.Body,1025))
    var e authorizationEvent
    if err!=nil||len(raw)>1024||json.Unmarshal(raw,&e)!=nil||e.Reset==nil||
        strings.TrimSpace(e.Epoch)==""||len(e.Epoch)>128||e.Cursor==0{return nil}
    return &e
}

func(v *verifier)observe(ctx context.Context,notify func()){
    backoff:=250*time.Millisecond
    for ctx.Err()==nil{
        start:=time.Now()
        e:=v.poll(ctx)
        if ctx.Err()!=nil{return}
        if v.feed.apply(e){notify()}
        delay:=50*time.Millisecond-time.Since(start)
        if e==nil{
            consumerstats.AuthFallbacks.Add(1)
            delay=backoff
            backoff=min(5*time.Second,backoff*2)
        }else{
            consumerstats.AuthHeartbeats.Add(1)
            backoff=250*time.Millisecond
        }
        if delay>0{select{case <-ctx.Done():return;case <-time.After(delay):}}
    }
}

// Per-stream lease for empty comment heartbeats only. Data delivery,
// tools, scheduling, resume and every DPoP request always check live.
type heartbeatLease struct{
    generation uint64
    until time.Time
}

func(l *heartbeatLease)check(ctx context.Context,v *verifier,a authorization,idle bool)bool{
    gen,healthy:=v.feed.snapshot()
    if idle&&healthy&&l.generation==gen&&time.Now().Before(l.until)&&time.Now().Before(a.expires)&&ctx.Err()==nil{
        consumerstats.AuthSaved.Add(1)
        return true
    }
    l.until=time.Time{}
    if !v.current(ctx,a){return false}
    if healthy{
        l.generation=gen
        l.until=time.Now().Add(5*time.Second)
    }
    return true
}
