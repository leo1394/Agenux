package execution

import (
    "agenux-cli/internal/adapter"
    "context"
    "encoding/json"
    "strings"
    "testing"
)
func TestPiReportDirectProtocolAndSanitizedFailure(t *testing.T){
    for _,mode:=range []string{"pi","pi-auth","pi-invalid"}{t.Run(mode,func(t *testing.T){
        profile,request:=fixedFixture(t,mode);profile.Protocol="pi-rpc";request.Text="/exit is data"
        reply:=runPiTask(context.Background(),profile,[]string{},request,nil)
        switch mode{case "pi":if reply.Status!="completed"||reply.Artifact!="fixed report"||reply.Model!="synthetic"||string(reply.Usage)!=`{"input":4,"output":2}`{t.Fatal("report did not complete",reply.Status)}
        case "pi-auth":if reply.Status!="failed"||reply.Failure!="PROVIDER_AUTH_REQUIRED"||reply.Artifact!=""{t.Fatal("authentication classification failed")}
        case "pi-invalid":if reply.Status!="failed"||reply.Artifact!=""{t.Fatal("malformed event accepted")}}
        raw,_:=json.Marshal(reply);if strings.Contains(string(raw),"synthetic detail"){t.Fatal("provider error leaked")}
    })}
}
func TestPiReportFixedFlagsCannotEnableTools(t *testing.T){
    native:=adapter.Profile{Type:"pi",Executable:"/opt/bun",PiEntry:"/opt/pi/cli.js"};profile:=FixedTaskProfile{Executable:native.Executable,Args:adapter.PiReportArgs(native.PiEntry)}
    if !validPiTaskProfile(profile,native){t.Fatal("fixed profile rejected")}
    profile.Args=profile.Args[:len(profile.Args)-1];if validPiTaskProfile(profile,native){t.Fatal("weakened flags accepted")}
}
