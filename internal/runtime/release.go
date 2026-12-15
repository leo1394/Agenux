package agentruntime

import (
    "agenux-cli/internal/platform"
    "agenux-cli/internal/adapter"
    "context"
    "encoding/hex"
    "encoding/json"
    "errors"
    "io"
    "os"
    "path/filepath"
    "strings"
)

// Some CLIs print a product name, a leading v or a build suffix. Only
// accept a single unambiguous version in the adapter's own release format.
func terminalVersion(d adapter.Definition,raw string)(string,error){
    found:=""
    for _,word:=range strings.Fields(d.CLI.VersionBanner(raw)){
        v:=strings.TrimPrefix(strings.Trim(word,"(),"),"v")
        if !releaseVersion(d,v){continue}
        if found!=""&&found!=v{return "",ErrIsolation}
        found=v
    }
    if found==""{return "",errors.New("unrecognized CLI version")}
    return found,nil
}

type caskArtifact struct{URL,SHA256 string}
type caskMetadata struct{
    Token,Version string
    URL,SHA256 string
    Variations map[string]caskArtifact
}

func caskRelease(ctx context.Context,d adapter.Definition,version,system,cpu string)(binaryRelease,error){
    body,err:=registryResponse(ctx,"https://formulae.brew.sh/api/cask/"+d.CLI.Cask+".json")
    if err!=nil{return binaryRelease{},err};defer body.Close()
    var info caskMetadata
    if json.NewDecoder(io.LimitReader(body,2<<20)).Decode(&info)!=nil{return binaryRelease{},ErrIsolation}
    return caskTarget(d,version,system,cpu,info)
}

func caskTarget(d adapter.Definition,want,system,cpu string,info caskMetadata)(binaryRelease,error){
    var m binaryRelease
    if info.Token!=d.CLI.Cask||cpu!="arm64"&&cpu!="amd64"{return m,ErrIsolation}
    artifact:=caskArtifact{info.URL,info.SHA256}
    switch system{
    case "darwin":
        if cpu=="amd64"{
            artifact=info.Variations["tahoe"]
            if artifact.URL==""{artifact=info.Variations["sequoia"]}
        }
    case "linux":
        if cpu=="amd64"{artifact=info.Variations["x86_64_linux"]}else{artifact=info.Variations["arm64_linux"]}
    default:return m,ErrIsolation
    }
    version,build,_:=strings.Cut(info.Version,",")
    if !releaseVersion(d,version)||want!="latest"&&want!=version{return m,errors.New("only the current verified CLI release is available")}
    expected,standalone:=d.CLI.ReleaseURL(version,build,system,cpu)
    if expected==""{return m,ErrIsolation}
    m.Standalone=standalone
    if artifact.URL!=expected||!digestOK(artifact.SHA256){return m,ErrIsolation}
    m.Version=version;m.Dist.Tarball=expected;m.Digest=artifact.SHA256
    return m,nil
}

func digestOK(s string)bool{
    raw,err:=hex.DecodeString(s);return err==nil&&len(raw)==32
}

// ZCode publishes a source workspace, not an independently versioned npm
// binary. Only accept an administrator's local, checksummed CLI build.
func localRelease(d adapter.Definition,want string)(binaryRelease,error){
    var m binaryRelease
    dir:=d.CLI.ManifestDir
    if dir==""{return m,ErrIsolation}
    path:=filepath.Join(dir,"latest")
    if platform.RootPath(path,false)!=nil{return m,errors.New("missing trusted CLI release manifest at "+path)}
    f,err:=os.Open(path);if err!=nil{return m,err};defer f.Close()
    data,err:=io.ReadAll(io.LimitReader(f,257));fields:=strings.Fields(string(data))
    if err!=nil||len(data)>256||len(fields)!=2||!releaseVersion(d,fields[0])||!digestOK(fields[1])||want!="latest"&&want!=fields[0]{return m,ErrIsolation}
    m.Local=filepath.Join(dir,fields[0]+".tar.gz")
    if platform.RootPath(m.Local,false)!=nil{return binaryRelease{},ErrIsolation}
    m.Version=fields[0];m.Digest=fields[1]
    return m,nil
}
