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
    native:=adapter.Profile{Type:"pi",Executable:"/opt/bun",PiEntry:"/opt/pi/cli.js"};profile:=FixedTaskProfile{Executable:native.Executable,Args:piReportArgs(native.PiEntry)}
    if !validPiTaskProfile(profile,native){t.Fatal("fixed profile rejected")}
    profile.Args=profile.Args[:len(profile.Args)-1];if validPiTaskProfile(profile,native){t.Fatal("weakened flags accepted")}
}
func TestPiReportUsageAndFrameLimits(t *testing.T){
    ctx,cancel:=context.WithCancel(context.Background());defer cancel();o:=&piTaskOutput{cancel:cancel,result:fixedTaskReply{Status:"failed"},usage:map[string]float64{}}
    line:=`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"one"}],"usage":{"input":3}}}`+"\n"
    if _,err:=o.Write([]byte(line[:25]));err!=nil{t.Fatal(err)};if _,err:=o.Write([]byte(line[25:]+line));err!=nil{t.Fatal(err)}
    if string(o.result.Usage)!=`{"input":6}`{t.Fatal("usage accumulation mismatch")}
    if _,err:=o.Write([]byte(strings.Repeat("x",262145)));err==nil{t.Fatal("oversized event accepted")};if ctx.Err()==nil{t.Fatal("oversized event did not cancel")}
}

func TestPiUsageAllowsNestedCostButValidatesTokenCounters(t *testing.T){
    output:=&piTaskOutput{cancel:func(){},usage:map[string]float64{}}
    if !output.consume([]byte(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"fixed"}],"usage":{"input":1,"cost":{"input":0.1}}}}`))||output.result.Artifact!="fixed"{t.Fatal("real Pi usage rejected")}
    if output.consume([]byte(`{"type":"message_end","message":{"role":"assistant","usage":{"input":{}}}}`)){t.Fatal("invalid counter accepted")}
}

func TestPiSystemBoundaryMessagesDoNotUseAssistantSchema(t *testing.T){
    output:=&piTaskOutput{cancel:func(){},usage:map[string]float64{}}
    for _,line:=range []string{
        `{"type":"agent_start"}`,
        `{"type":"turn_start"}`,
        `{"type":"message_start","message":{"role":"system","content":"","sections":{"identity":"synthetic"},"timestamp":1}}`,
        `{"type":"message_end","message":{"role":"system","content":"","sections":{"identity":"synthetic"},"timestamp":1}}`,
        `{"type":"message_end","message":{"role":"user","content":"synthetic"}}`,
        `{"type":"message_end","message":{"role":"assistant","model":"synthetic","content":[{"type":"text","text":"fixed"}],"usage":{"input":1},"stopReason":"stop"}}`,
        `{"type":"agent_settled"}`,
    }{if !output.consume([]byte(line)){t.Fatal("valid Pi boundary event rejected",line)}}
    if output.result.Artifact!="fixed"||output.result.Status!="completed"{t.Fatal("assistant output lost")}
    malformed:=&piTaskOutput{cancel:func(){},usage:map[string]float64{}}
    if malformed.consume([]byte(`{"type":"message_end","message":{"role":"assistant","content":"invalid assistant content"}}`)){t.Fatal("invalid assistant schema accepted")}
}
