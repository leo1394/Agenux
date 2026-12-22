package consumerhttp

import (
    "agenux-cli/internal/consumerstats"
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/core"
    "agenux-cli/internal/identity"
    sessions "agenux-cli/internal/session"
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "log"
    "net/http"
    "net"
    "regexp"
    "slices"
    "strings"
    "time"

)

type gateway struct{
    auth *verifier
    service *core.TextService
}

var validID=regexp.MustCompile(`^[a-zA-Z0-9_-]{32}$`)
func Handler(c Config,origin string,service *core.TextService)(http.Handler,error){
    if c.Route!=nil{return nil,core.ErrConfig}
    return consumerHandler(c,origin,service)
}

func consumerHandler(c Config,origin string,service *core.TextService)(http.Handler,error){
    if service==nil{return nil,unavailable}
    verifier,err:=newVerifier(c,origin,service.Instance())
    if err!=nil{return nil,err}
    if c.Route!=nil{
        root,id,kind:=service.RouteBinding()
        b:=routeBinding{c.Route.ID,id,kind,root,verifier.pool}
        verifier.target=verifier.tags.socketKey(c.Route.Allocation.socketKey(b.key()))
    }
    if c.AuthorizationEvents{
        verifier.feed=&authorizationFeed{}
        service.ObserveAuthorization(verifier.observe)
    }
    g:=&gateway{auth:verifier,service:service}
    return measuredHandler{g.routes()},nil
}

type measuredHandler struct{http.Handler}
func(measuredHandler)ConnState(_ net.Conn,state http.ConnState){
    switch state{
    case http.StateNew:consumerstats.Connections.Add(1)
    case http.StateClosed,http.StateHijacked:consumerstats.Connections.Add(-1)
    }
}

func(g *gateway)routes()http.Handler{
    mux:=http.NewServeMux()
    mount:=func(pattern,scope string,action func(http.ResponseWriter,*http.Request,authorization)){
        mux.HandleFunc(pattern,func(w http.ResponseWriter,r *http.Request){
            w.Header().Set("Cache-Control","no-store")
            a,err:=g.auth.authorize(r,scope)
            if err!=nil{
                code:=401
                if errors.Is(err,unavailable){code=503}
                if errors.Is(err,forbidden){code=403}
                if code==401{w.Header().Set("WWW-Authenticate","DPoP")}
                log.Printf("event=consumer-denied route=%q status=%d",pattern,code)
                w.WriteHeader(code)
                return
            }
            log.Printf("event=consumer-request route=%q",pattern)
            limit:=int64(70000)
            if scope==string(identity.InvokeTools)||scope=="chat:send"&&r.Header.Get("Agenux-Tools")=="1"{limit=256<<10}
            if scope==string(identity.InvokeTools)&&r.PathValue("action")=="result"&&slices.Contains(strings.Fields(a.granted),"app:snapshot"){limit=1536<<10}
            if scope==string(identity.UploadAttachment){limit=attachment.MaxBytes+1}
            r.Body=http.MaxBytesReader(w,r.Body,limit)
            action(w,r,a)
        })
    }
    mount("POST /v1/sessions/{id}/tool-calls/{call}/{action}",string(identity.InvokeTools),g.toolAction)
    mount("POST /v1/sessions","session:create",g.create)
    mount("GET /v1/sessions","session:read",g.list)
    mount("POST /v1/sessions/{id}/claim","session:create",g.claim)
    mount("POST /v1/sessions/{id}/messages","chat:send",g.send)
    mount("DELETE /v1/sessions/{id}/messages/{message}","chat:send",g.cancelMessage)
    mount("GET /v1/sessions/{id}/events","session:read",g.stream)
    mount("GET /v1/capabilities","session:read",g.capabilities)
    if g.auth.cfg.Route!=nil{
        mux.Handle("POST "+statusPath,workerStatus(g.service))
        mux.HandleFunc("GET /internal/v1/capabilities",g.poolRead)
        mux.HandleFunc("GET /internal/v1/sessions",g.poolRead)
        mux.HandleFunc("GET /internal/ready",func(w http.ResponseWriter,r *http.Request){w.WriteHeader(204)})
    }
    mount("POST /v1/sessions/{id}/attachments",string(identity.UploadAttachment),g.upload)
    mount("GET /v1/sessions/{id}/attachments",string(identity.ReadAttachment),g.attachments)
    mount("GET /v1/sessions/{id}/attachments/{file}",string(identity.ReadAttachment),g.download)
    mount("DELETE /v1/sessions/{id}/attachments/{file}",string(identity.DeleteAttachment),g.deleteAttachment)
    return mux
}

func reply(w http.ResponseWriter,status int,v any){
    w.Header().Set("Content-Type","application/json")
    w.WriteHeader(status)
    json.NewEncoder(w).Encode(v)
}

func parse(r *http.Request,v any)bool{
    dec:=json.NewDecoder(r.Body)
    dec.DisallowUnknownFields()
    return dec.Decode(v)==nil && dec.Decode(new(any))==io.EOF
}

func(g *gateway)create(w http.ResponseWriter,r *http.Request,a authorization){
    var body map[string]any
    if !parse(r,&body) || body==nil || len(body)!=0{w.WriteHeader(400);return}
    if route:=g.auth.cfg.Route;route!=nil{
        key,ok:=createKey(r)
        if !ok{w.WriteHeader(400);return}
        root,instance,kind:=g.service.RouteBinding()
        b:=routeBinding{route.ID,instance,kind,root,g.auth.pool}
        if key!=""&&pinRoute(route.Directory,creationName(a.owner,key),b.key())!=nil{w.WriteHeader(503);return}
        id,err:=g.service.CreateRouted(a.sessions,key)
        if err!=nil{w.WriteHeader(textStatus(err));return}
        if err=b.publish(route.Directory,id);err!=nil{w.WriteHeader(503);return}
        reply(w,201,map[string]string{"id":id})
        return
    }
    id,err:=g.service.Create(a.sessions)
    if err!=nil{w.WriteHeader(textStatus(err));return}
    reply(w,201,map[string]string{"id":id})
}

func(g *gateway)list(w http.ResponseWriter,r *http.Request,a authorization){
    ids,err:=g.service.List(a.sessions)
    if err!=nil{w.WriteHeader(textStatus(err));return}
    rows:=[]map[string]string{}
    for _,id:=range ids{rows=append(rows,map[string]string{"id":id})}
    reply(w,200,map[string]any{"sessions":rows})
}

func(g *gateway)send(w http.ResponseWriter,r *http.Request,a authorization){
    id:=r.PathValue("id")
    if !validID.MatchString(id){w.WriteHeader(404);return}
    var input struct{Text *string;Parts []attachment.Part;Page json.RawMessage `json:"app_context"`;Binding *core.ToolBinding `json:"tool_binding"`}
    key:=r.Header.Get("Idempotency-Key")
    if !parse(r,&input)||len(r.Header.Values("Idempotency-Key"))!=1||(input.Text==nil)==(input.Parts==nil){w.WriteHeader(400);return}
    if input.Text!=nil{input.Parts=[]attachment.Part{{Type:"text",Text:*input.Text}}}
    if (input.Binding!=nil)!=(r.Header.Get("Agenux-Tools")=="1"){w.WriteHeader(400);return}
    message,err:=g.service.SubmitWithContext(a.sessions,id,key,input.Parts,func(ctx context.Context)bool{return g.auth.current(ctx,a)},a.tools(),input.Binding,input.Page)
    if err==sessions.ErrLimit{consumerstats.Rejected.Add(1);w.Header().Set("Retry-After","2")}
    if err!=nil{w.WriteHeader(textStatus(err));return}
    reply(w,202,map[string]string{"id":message})
}

func(g *gateway)cancelMessage(w http.ResponseWriter,r *http.Request,a authorization){
    sid,mid:=r.PathValue("id"),r.PathValue("message")
    if !validID.MatchString(sid)||!validID.MatchString(mid){w.WriteHeader(404);return}
    if err:=g.service.CancelMessage(a.sessions,a.tools(),sid,mid);err!=nil{w.WriteHeader(textStatus(err));return}
    w.WriteHeader(http.StatusNoContent)
}

func textStatus(err error)int{
    switch err{
    case nil:return 200
    case core.ErrTextInput,attachment.ErrInvalid:return 400
    case attachment.ErrMissing:return 404
    case attachment.ErrConflict:return 409
    case attachment.ErrLimit:return 413
    case attachment.ErrUnsupported:return 415
    case identity.ErrRevoked:return 403
    case identity.ErrUnsupported:return 422
    case sessions.ErrNotFound:return 404
    case sessions.ErrTextBusy:return 409
    case core.ErrTextCursor:return 410
    case sessions.ErrLimit:return 429
    default:return 503
    }
}

func(g *gateway)stream(w http.ResponseWriter,r *http.Request,a authorization){
    id:=r.PathValue("id")
    if !validID.MatchString(id){w.WriteHeader(404);return}
    binding,mid:=r.Header.Get("Agenux-Tool-Binding"),r.Header.Get("Agenux-Tool-Message")
    if (binding!=""||mid!="")&&(!validID.MatchString(binding)||!validID.MatchString(mid)){w.WriteHeader(400);return}
    consumerstats.Streams.Add(1);defer consumerstats.Streams.Add(-1)
    sent:=""
    cursor:=core.TextCursor{Last:r.Header.Get("Last-Event-ID")}
    ctx:=r.Context()
    var lease heartbeatLease
    invalidated:=g.service.AuthorizationChanges()
    tick:=time.NewTicker(time.Second)
    defer tick.Stop()
    rc:=http.NewResponseController(w)
    first:=true
    var unsubscribe func()
    defer func(){if unsubscribe!=nil{unsubscribe()}}()
    for{
        changed,stop:=g.service.Watch(a.sessions,id)
        unsubscribe=stop
        pending,err:=g.service.Events(a.sessions,id,&cursor)
        if err!=nil{if first{w.WriteHeader(textStatus(err))};return}
        if first{
            w.Header().Set("Content-Type","text/event-stream")
            w.Header().Set("X-Accel-Buffering","no")
            first=false
        }
        rc.SetWriteDeadline(time.Now().Add(2*time.Second))
        if len(pending)==0{fmt.Fprint(w,": live\n\n")}
        for _,e:=range pending{
            if !time.Now().Before(a.expires){return}
            data,_:=json.Marshal(e)
            if _,err=fmt.Fprintf(w,"id: %s\nevent: %s\ndata: %s\n\n",e.Cursor,e.Kind,data);err!=nil{return}
            cursor.Last=e.Cursor
        }
        if binding!=""&&time.Now().Before(a.expires){
            call:=g.service.PendingTool(a.sessions,a.tools(),id,mid,binding)
            if call!=""&&call!=sent{
                if _,err=fmt.Fprintf(w,"id: %s\nevent: tool.requested\ndata: {\"message_id\":\"%s\",\"call_id\":\"%s\"}\n\n",call,mid,call);err!=nil{return}
                sent=call
            }
        }
        if rc.Flush()!=nil{return}
        if changed!=nil&&len(pending)>=64{
            stop()
            if !lease.check(ctx,g.auth,a,false){return}
            continue
        }
    wait:
        for{
            select{
            case <-ctx.Done():return
            case <-changed:break wait
            case <-invalidated:
                invalidated=g.service.AuthorizationChanges()
                if !lease.check(ctx,g.auth,a,false){return}
            case <-tick.C:
                if changed==nil{break wait}
                if !lease.check(ctx,g.auth,a,true){return}
                rc.SetWriteDeadline(time.Now().Add(2*time.Second))
                if _,err=fmt.Fprint(w,": live\n\n");err!=nil||rc.Flush()!=nil{return}
            }
        }
        stop()
        if !lease.check(ctx,g.auth,a,false){return}
    }
}

func(a authorization)tools()core.ToolAccess{
    return core.ToolAccess{Client:a.client,Grant:a.grant,Thumb:a.thumb,Allowed:a.allowed,Scopes:strings.Fields(a.granted),Granted:a.toolsGranted}
}

func(g *gateway)toolAction(w http.ResponseWriter,r *http.Request,a authorization){
    sid,cid:=r.PathValue("id"),r.PathValue("call")
    var body struct{Message string `json:"message_id"`;Binding string;Ticket string;Result *core.ToolReply}
    if !validID.MatchString(sid)||!validID.MatchString(cid)||!parse(r,&body)||!validID.MatchString(body.Message)||!validID.MatchString(body.Binding){w.WriteHeader(400);return}
    out,err:=g.service.ToolAction(a.sessions,a.tools(),sid,body.Message,body.Binding,cid,r.PathValue("action"),body.Ticket,body.Result)
    if err!=nil{w.WriteHeader(textStatus(err));return}
    reply(w,200,out)
}
