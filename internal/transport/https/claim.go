package consumerhttp

import (
    "errors"
    "log"
    "net/http"
)

func(g *gateway)claim(w http.ResponseWriter,r *http.Request,account authorization){
    id:=r.PathValue("id")
    if !validID.MatchString(id){w.WriteHeader(404);return}
    var intent struct{Confirm bool}
    if !parse(r,&intent) || !intent.Confirm{w.WriteHeader(400);return}
    second:=r.Clone(r.Context())
    second.Header["Authorization"]=r.Header.Values("Anonymous-Authorization")
    second.Header["Dpop"]=r.Header.Values("Anonymous-DPoP")
    if g.auth.cfg.Route!=nil{second.Header.Set(ticketHeader,r.Header.Get(guestHeader))}
    guest,err:=g.auth.authorize(second,"session:read")
    if err!=nil{
        if errors.Is(err,unavailable){w.WriteHeader(503)}else{w.WriteHeader(401)}
        return
    }
    status:=textStatus(g.service.Claim(account.sessions,guest.sessions,id))
    log.Printf("event=consumer-claim from=%s to=%s status=%d",guest.owner,account.owner,status)
    if status!=200{w.WriteHeader(status);return}
    reply(w,200,map[string]string{"id":id})
}
