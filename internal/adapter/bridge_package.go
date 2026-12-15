package adapter

import (
    "bufio"
    "context"
    "encoding/json"
    "errors"
    "io"
    "net/http"
    "regexp"
    "path/filepath"
    "strings"
    "time"
)

// Only compiled definitions may supply release metadata and probe logic.
// The runtime owns process privileges, filesystem staging, locks and rollback.
type BridgePackage struct{
    Requirement,Name,Registry,Entry string
    InstallArgs func(string)[]string
    Compatible func(string,string)bool
    History func(string)([]byte,error)
    ProbeEnvironment func(string)[]string
    ProbeArgs func(string,string,string)[]string
    Verify func(io.Writer,io.Reader)error
}

var stableBridgeVersion=regexp.MustCompile(`^[0-9]+[.][0-9]+[.][0-9]+$`)

func(p BridgePackage)Resolve(ctx context.Context,requested string)(string,error){
    if p.Name==""{return "",ErrProfile}
    if requested!="" && requested!="latest" && !stableBridgeVersion.MatchString(requested){return "",errors.New("expected stable Pi version X.Y.Z")}
    if requested==""{requested="latest"}
    req,err:=http.NewRequestWithContext(ctx,"GET",p.Registry+requested,nil)
    if err!=nil{return "",err}
    client:=http.Client{Timeout:20*time.Second}
    resp,err:=client.Do(req);if err!=nil{return "",err};defer resp.Body.Close()
    var pkg struct{Name,Version string}
    if resp.StatusCode!=200||json.NewDecoder(io.LimitReader(resp.Body,4<<20)).Decode(&pkg)!=nil||pkg.Name!=p.Name||!stableBridgeVersion.MatchString(pkg.Version)||(requested!="latest"&&requested!=pkg.Version){return "",errors.New("cannot resolve requested Pi release")}
    return pkg.Version,nil
}

const probeSessionID="1faa01d1-4153-47ae-8eeb-a3f79c04cb96"
func piPackagePlan()BridgePackage{
    const name="@earendil-works/pi-coding-agent"
    return BridgePackage{
        Requirement:"pi-agent",Name:name,Registry:"https://registry.npmjs.org/@earendil-works%2fpi-coding-agent/",Entry:"node_modules/"+PiCLIPath,
        InstallArgs:func(version string)[]string{return []string{"add","--ignore-scripts","--registry","https://registry.npmjs.org",name+"@"+version}},
        Compatible:func(a,b string)bool{return stableBridgeVersion.MatchString(a)&&stableBridgeVersion.MatchString(b)&&strings.SplitN(a,".",2)[0]==strings.SplitN(b,".",2)[0]},
        ProbeEnvironment:func(dir string)[]string{return []string{"PI_CODING_AGENT_DIR="+filepath.Join(dir,"pi-config"),"PI_SKIP_VERSION_CHECK=1"}},
        History:piProbeHistory,ProbeArgs:PiProbeArgs,Verify:verifyPiProbe,
    }
}
func piProbeHistory(dir string)([]byte,error){
    header:=map[string]any{"type":"session","version":3,"id":probeSessionID,"timestamp":"2025-01-01T00:00:00.000Z","cwd":dir}
    encoded,err:=json.Marshal(header);if err!=nil{return nil,err}
    return encoded,nil
}
func verifyPiProbe(stdin io.Writer,stdout io.Reader)error{
    if _,err:=io.WriteString(stdin,"{\"id\":\"probe\",\"type\":\"get_state\"}\n");err!=nil{return err}
    scanner:=bufio.NewScanner(io.LimitReader(stdout,2<<20));scanner.Buffer(make([]byte,4096),1<<20)
    for scanner.Scan(){var result struct{ID,Type string;Success bool;Data struct{SessionID string}}
        if json.Unmarshal(scanner.Bytes(),&result)==nil&&result.ID=="probe"&&result.Type=="response"&&result.Success&&result.Data.SessionID==probeSessionID{return nil}}
    return errors.New("staged Pi failed the RPC session compatibility check")
}
