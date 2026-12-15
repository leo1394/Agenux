package consumerhttp

import (
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/identity"
    "context"
    "net/http"
    "time"
)

func(g *gateway)capabilities(w http.ResponseWriter,r *http.Request,a authorization){
    c,err:=g.service.Capabilities(a.sessions)
    if err!=nil{w.WriteHeader(textStatus(err));return}
    reply(w,200,c)
}

func(g *gateway)upload(w http.ResponseWriter,r *http.Request,a authorization){
    if r.ContentLength>attachment.MaxBytes{w.WriteHeader(413);return}
    for _,name:=range []string{"Content-Type","X-Content-SHA256","Idempotency-Key"}{
        if len(r.Header.Values(name))!=1{w.WriteHeader(400);return}
    }
    if r.Header.Get("Content-Encoding")!=""{w.WriteHeader(415);return}
    meta,err:=g.service.Upload(r.Context(),a.sessions,r.PathValue("id"),r.Header.Get("Idempotency-Key"),r.Header.Get("Content-Type"),r.Header.Get("X-Content-SHA256"),r.Body,func(ctx context.Context)bool{return g.auth.current(ctx,a)})
    if err!=nil{w.WriteHeader(textStatus(err));return}
    reply(w,201,meta)
}

func(g *gateway)attachments(w http.ResponseWriter,r *http.Request,a authorization){
    rows,err:=g.service.Attachments(a.sessions,r.PathValue("id"))
    if err!=nil{w.WriteHeader(textStatus(err));return}
    reply(w,200,map[string]any{"attachments":rows})
}

func(g *gateway)download(w http.ResponseWriter,r *http.Request,a authorization){
    sent:=false
    err:=g.service.Download(a.sessions,r.PathValue("id"),r.PathValue("file"),func(file attachment.File)error{
        if !g.auth.current(r.Context(),a){return identity.ErrRevoked}
        w.Header().Set("Content-Type","application/octet-stream")
        w.Header().Set("Content-Disposition","attachment")
        w.Header().Set("X-Content-Type-Options","nosniff")
        w.Header().Set("X-Content-SHA256",file.SHA256)
        http.NewResponseController(w).SetWriteDeadline(time.Now().Add(15*time.Second))
        sent=true
        _,err:=w.Write(file.Data)
        return err
    })
    if err!=nil&&!sent{w.WriteHeader(textStatus(err))}
}

func(g *gateway)deleteAttachment(w http.ResponseWriter,r *http.Request,a authorization){
    err:=g.service.DeleteAttachment(a.sessions,r.PathValue("id"),r.PathValue("file"))
    if err!=nil{w.WriteHeader(textStatus(err));return}
    w.WriteHeader(204)
}
