package consumerhttp

import (
    "agenux-cli/internal/core"
    "context"
    "encoding/json"
    "io"
    "net/http"
    "slices"
    "strings"
    "time"
)

// Each reader redeems its own ticket for the original public path.
func(g *gateway)poolRead(w http.ResponseWriter,r *http.Request){
    r.URL.Path=strings.TrimPrefix(r.URL.Path,"/internal")
    a,err:=g.auth.authorize(r,"session:read")
    if err!=nil{authError(w,err);return}
    if r.URL.Path=="/v1/sessions"{g.list(w,r,a);return}
    g.capabilities(w,r,a)
}

type visibleSession struct{ID string `json:"id"`}
type readResult struct{
    core.Capabilities
    Sessions []visibleSession `json:"sessions"`
    failure int
}

func(h *router)read(ctx context.Context,r *http.Request,t *target,a *authorization)readResult{
    req,err:=http.NewRequestWithContext(ctx,"GET","http://localhost/internal"+r.URL.Path,nil)
    if err!=nil{return readResult{failure:503}}
    ticket:=h.authority.issue(t,r,a,false)
    defer h.authority.pending.Delete(ticket)
    req.Header.Set(ticketHeader,ticket)
    resp,err:=t.transport.RoundTrip(req)
    if err!=nil{return readResult{failure:503}}
    defer resp.Body.Close()
    if resp.StatusCode==401||resp.StatusCode==403{return readResult{failure:resp.StatusCode}}
    if resp.StatusCode!=200{return readResult{failure:503}}
    var result readResult
    raw,err:=io.ReadAll(io.LimitReader(resp.Body,131073))
    if err!=nil||len(raw)>131072||json.Unmarshal(raw,&result)!=nil{return readResult{failure:503}}
    return result
}

// The original capability call has no SID. Only advertise features that
// work for every eligible service, including sessions still draining.
func intersect(c *core.Capabilities,b core.Capabilities){
    c.AppContext=c.AppContext&&b.AppContext
    c.AppContextVersion=min(c.AppContextVersion,b.AppContextVersion)
    if !c.AppContext{c.AppContextVersion=0}
    c.ClientTools=c.ClientTools&&b.ClientTools
    c.Upload=c.Upload&&b.Upload
    c.Read=c.Read&&b.Read
    c.Delete=c.Delete&&b.Delete
    c.MaxBytes=min(c.MaxBytes,b.MaxBytes)
    c.MaxTurnBytes=min(c.MaxTurnBytes,b.MaxTurnBytes)
    c.MaxFiles=min(c.MaxFiles,b.MaxFiles)
    c.Lifetime=min(c.Lifetime,b.Lifetime)
    c.Media=slices.DeleteFunc(c.Media,func(kind string)bool{
        return !slices.Contains(b.Media,kind)||c.Modes[kind]!=b.Modes[kind]
    })
    for kind:=range c.Modes{
        if !slices.Contains(c.Media,kind){delete(c.Modes,kind)}
    }
    if len(c.Media)==0{c.Upload=false}
}

func(h *router)aggregate(w http.ResponseWriter,r *http.Request){
    a,err:=h.auth.authorize(r,"session:read")
    if err!=nil{authError(w,err);return}
    pool:=h.allowed(a)
    if len(pool)==0{w.WriteHeader(403);return}
    ctx,cancel:=context.WithTimeout(r.Context(),4*time.Second)
    defer cancel()
    results:=make([]readResult,len(pool))
    done:=make(chan struct{},len(pool))
    for i,t:=range pool{
        go func(){results[i]=h.read(ctx,r,t,&a);done<-struct{}{}}()
    }
    for range pool{<-done}
    rows:=[]visibleSession{}
    seen:=map[string]bool{}
    var caps core.Capabilities
    for i,result:=range results{
        if result.failure!=0{
            if result.failure==401{w.Header().Set("WWW-Authenticate","DPoP")}
            w.WriteHeader(result.failure)
            return
        }
        if r.URL.Path=="/v1/capabilities"{
            if result.Media==nil||result.Modes==nil{w.WriteHeader(503);return}
            if i==0{caps=result.Capabilities}else{intersect(&caps,result.Capabilities)}
            continue
        }
        if result.Sessions==nil{w.WriteHeader(503);return}
        for _,s:=range result.Sessions{
            if !validID.MatchString(s.ID)||seen[s.ID]{w.WriteHeader(503);return}
            seen[s.ID]=true
            rows=append(rows,s)
        }
    }
    if r.URL.Path=="/v1/capabilities"{reply(w,200,caps);return}
    slices.SortFunc(rows,func(a,b visibleSession)int{return strings.Compare(a.ID,b.ID)})
    reply(w,200,map[string]any{"sessions":rows})
}
