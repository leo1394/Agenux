package consumerhttp

import (
    "crypto/sha256"
    "encoding/hex"
    "errors"
    "regexp"
    "slices"
    "strings"
)

var serviceTag=regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)
var errServiceTags=errors.New("invalid Tags: use up to 64 distinct comma-separated labels matching [a-z][a-z0-9_-]{0,62}")

type serviceTags []string

// CSV is for operator configuration only. Private grants use canonical arrays.
func ValidateServiceTags(value string)error{
    _,err:=parseServiceTags(value)
    return err
}

func parseServiceTags(value string)(serviceTags,error){
    if value==""{return nil,errServiceTags}
    tags:=serviceTags(strings.SplitN(value,",",65))
    for i,t:=range tags{
        t=strings.TrimSpace(t)
        for _,r:=range t{if r>127{return nil,errServiceTags}}
        tags[i]=strings.ToLower(t)
    }
    if !tags.valid(){return nil,errServiceTags}
    slices.Sort(tags)
    return tags,nil
}

func(tags serviceTags)valid()bool{
    if len(tags)>64{return false}
    for i,t:=range tags{
        if !serviceTag.MatchString(t)||slices.Contains(tags[:i],t){return false}
    }
    return true
}

// Changing tags must not change SID ownership. A stale Router and a worker
// with different assignments must not share a private endpoint, either.
func(tags serviceTags)socketKey(key string)string{
    sum:=sha256.Sum256([]byte(key+"\x00"+strings.Join(tags,",")))
    return hex.EncodeToString(sum[:])
}

func(a authorization)permits(tags serviceTags)bool{
    for _,tag:=range a.tags{if slices.Contains(tags,tag){return true}}
    return false
}
