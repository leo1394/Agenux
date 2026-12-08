package adapter

import (
    "bytes"
    "context"
    "encoding/json"
    "io"
    "net"
    "net/http"
    "net/url"
    "strconv"
    "time"
)

// OpenCodeCreator is for a launcher-owned, authenticated local native API, not
// an external.attach endpoint. The launcher owns startup, UID and shutdown.
// Neither endpoint nor credentials may originate in a client RPC.
func OpenCodeCreator(endpoint,username,password string)(Creator,error){
    u,err:=url.Parse(endpoint)
    if err!=nil||u.Scheme!="http"||u.User!=nil||u.RawQuery!=""||u.Fragment!=""||(u.Path!=""&&u.Path!="/")||username==""||password==""{return nil,ErrProfile}
    ip:=net.ParseIP(u.Hostname());port,err:=strconv.Atoi(u.Port())
    if ip==nil||!ip.IsLoopback()||err!=nil||port<1||port>65535{return nil,ErrProfile}
    // No environment proxy, redirects, automatic request retries, or unbounded
    // response body. Credentials never enter native binding metadata/errors.
    transport:=&http.Transport{Proxy:nil,DisableKeepAlives:true,DialContext:(&net.Dialer{Timeout:5*time.Second}).DialContext,ResponseHeaderTimeout:10*time.Second,MaxResponseHeaderBytes:16384}
    client:=&http.Client{Transport:transport,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
    base:=*u
    return func(ctx context.Context,plan Plan)(string,error){
        if ctx==nil||!absolute(plan.Directory){return "",ErrProfile}
        ctx,cancel:=context.WithTimeout(ctx,15*time.Second);defer cancel()
        target:=base;target.Path="/session";query:=url.Values{};query.Set("directory",plan.Directory);target.RawQuery=query.Encode()
        request,err:=http.NewRequestWithContext(ctx,http.MethodPost,target.String(),bytes.NewBufferString("{}"));if err!=nil{return "",ErrNative}
        request.Header.Set("Content-Type","application/json");request.SetBasicAuth(username,password)
        response,err:=client.Do(request);if err!=nil{return "",ErrNative};defer response.Body.Close()
        if response.StatusCode<200||response.StatusCode>=300{return "",ErrNative}
        data,err:=io.ReadAll(io.LimitReader(response.Body,65537));if err!=nil||len(data)>65536{return "",ErrNative}
        var result struct{ID string `json:"id"`;Directory string `json:"directory"`}
        if json.Unmarshal(data,&result)!=nil||!nativeID.MatchString(result.ID)||(result.Directory!=""&&result.Directory!=plan.Directory){return "",ErrNative}
        return result.ID,nil
    },nil
}
