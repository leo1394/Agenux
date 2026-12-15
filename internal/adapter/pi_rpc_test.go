package adapter

import (
    "context"
    "strings"
    "testing"
)

func TestPiReportUsageAndFrameLimits(t *testing.T){
    ctx,cancel:=context.WithCancel(context.Background());defer cancel();o:=&piTaskOutput{cancel:cancel,result:PiReport{Status:"failed"},usage:map[string]float64{}}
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
