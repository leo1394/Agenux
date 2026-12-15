package agentruntime

import (
    "agenux-cli/internal/adapter"
    "context"
    "errors"
    "os"
    "path/filepath"
    "regexp"
    "strconv"
    "strings"
)

var releaseCandidate=regexp.MustCompile("^[0-9]+[.][0-9]+[.][0-9]+-rc[.][0-9]+$")

func releaseVersion(d adapter.Definition,v string)bool{
    if len(v)>64{return false}
    return semanticVersion.MatchString(v)||d.CLI.ReleaseCandidates&&releaseCandidate.MatchString(v)
}

func(r RuntimeRevisions)validRevision(v string)bool{
    return v==deployedVersion||releaseVersion(adapter.Lookup(r.Native.Type),v)
}

func upgradeOrder(d adapter.Definition,current,next string)(int,error){
    if !releaseVersion(d,current)||!releaseVersion(d,next){return 0,errors.New("unknown runtime version")}
    if current==next{return 0,nil}
    parts:=func(s string)([4]int,error){
        a:=[4]int{0,0,0,1<<30}
        for i,v:=range strings.Split(strings.Replace(s,"-rc.",".",1),"."){
            n,err:=strconv.ParseUint(v,10,30);if err!=nil{return a,err};a[i]=int(n)
        }
        return a,nil
    }
    a,err:=parts(current);if err!=nil{return 0,err}
    b,err:=parts(next);if err!=nil{return 0,err}
    if a[0]!=b[0]{return 0,errors.New("runtime major version change requires offline migration")}
    for i:=range a{
        if a[i]<b[i]{return 1,nil}
        if a[i]>b[i]{return -1,nil}
    }
    return 0,nil
}

func(r RuntimeRevisions)autoEnabled()(bool,error){
    data,err:=os.ReadFile(filepath.Join(r.Root,"auto-upgrade"))
    if os.IsNotExist(err){return true,nil}
    if err!=nil{return false,err}
    switch string(data){case "on":return true,nil;case "off":return false,nil}
    return false,errors.New("invalid automatic upgrade setting")
}

func(r RuntimeRevisions)setAuto(enabled bool)error{
    value:="off";if enabled{value="on"}
    return AtomicRuntimeFile(filepath.Join(r.Root,"auto-upgrade"),[]byte(value))
}
func(r RuntimeRevisions)SetAutoUpgrade(enabled bool)error{
    lock,err:=r.changeLock();if err!=nil{return err};defer lock.Close()
    return r.setAuto(enabled)
}

// The supervisor does not pass client arguments, environment or credentials.
// Recheck the switch under the upgrade lock after resolving remote metadata.
func(r RuntimeRevisions)AutoUpgrade(ctx context.Context)error{
    if os.Geteuid()!=0||!adapter.Lookup(r.Native.Type).System(){return ErrIsolation}
    if err:=r.Init();err!=nil{return err}
    if on,err:=r.autoEnabled();err!=nil||!on{return err}
    if adapter.Lookup(r.Native.Type).UsesBridge(){
        version,err:=adapter.Lookup(r.Native.Type).Package.Resolve(ctx,"latest");if err!=nil{return err}
        return r.upgradeBridge(ctx,version,false,true,false)
    }
    return r.upgradeBinary(ctx,"latest",false,true)
}
