package session

import "agenux-cli/internal/identity"

func ValidateOfflineCatalog(data []byte,instance string,principals []string)error{
    if len(data)>1048576||!identity.ValidPrincipalID(instance){return ErrState}
    r:=&Repository{instanceID:instance};d,err:=r.decode(data);if err!=nil{return err}
    owners:=map[string]bool{};for _,p:=range principals{if !identity.ValidPrincipalID(p)||owners[p]{return ErrState};owners[p]=true}
    for _,row:=range d.Sessions{if !owners[row.PrincipalID]{return ErrState}}
    for _,row:=range d.Projects{if !owners[row.PrincipalID]||row.Pending{return ErrState}}
    return nil
}
