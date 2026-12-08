package main

import (
    "bytes"
    "encoding/json"
    "os"
    "path/filepath"
    "strconv"
    "strings"
    "testing"
)
func TestACPTaskPeer(t *testing.T){
    found:=false;for _,arg:=range os.Args{if arg=="--acp-task-peer"{found=true}};if !found{return}
    decoder:=json.NewDecoder(os.Stdin);encoder:=json.NewEncoder(os.Stdout)
    for id:=1;id<=3;id++{
        var p packet;if decoder.Decode(&p)!=nil{os.Exit(2)}
        if string(p.ID)!=strconv.Itoa(id){os.Exit(3)}
        result:=any(map[string]any{"protocolVersion":1})
        if id==2{result=map[string]any{"sessionId":"synthetic-session"}}
        if id==3{
            if p.Method!="session/prompt"||!bytes.Contains(p.Params,[]byte("literal")){os.Exit(4)}
            encoder.Encode(map[string]any{"jsonrpc":"2.0","id":10,"method":"session/request_permission","params":map[string]any{}})
            var response packet;if decoder.Decode(&response)!=nil||!bytes.Contains(response.Result,[]byte("cancelled")){os.Exit(5)}
            encoder.Encode(map[string]any{"jsonrpc":"2.0","method":"session/update","params":map[string]any{"sessionId":"other","update":map[string]any{"sessionUpdate":"agent_message_chunk","content":map[string]any{"type":"text","text":"wrong session"}}}})
            encoder.Encode(map[string]any{"jsonrpc":"2.0","method":"session/update","params":map[string]any{"sessionId":"synthetic-session","update":map[string]any{"sessionUpdate":"agent_message_chunk","content":map[string]any{"type":"text","text":"synthetic report"}}}})
            result=map[string]any{"stopReason":"end_turn","usage":map[string]int{"output":2}}
        }
        encoder.Encode(map[string]any{"jsonrpc":"2.0","id":id,"result":result})
    };os.Exit(0)
}
func TestACPTaskFixedReportAndDeniedPermission(t *testing.T){
    if os.Geteuid()==0{t.Skip("ordinary execution identity required")}
    binary,err:=os.Executable();if err!=nil{t.Fatal(err)}
    script:=filepath.Join(t.TempDir(),"opencode")
    content:="#!/bin/sh\nexec "+strconv.Quote(binary)+" -test.run=^TestACPTaskPeer$ -- --acp-task-peer\n"
    if err=os.WriteFile(script,[]byte(content),0700);err!=nil{t.Fatal(err)}
    var output bytes.Buffer
    if err=acpTask([]string{"--executable",script},strings.NewReader(`{"text":"literal $(never executed)","profile":"opencode-report"}`),&output);err!=nil{t.Fatal(err)}
    var result struct{Parts []struct{Text string};Usage map[string]int};if json.Unmarshal(output.Bytes(),&result)!=nil||len(result.Parts)!=1||result.Parts[0].Text!="synthetic report"||result.Usage["output"]!=2{t.Fatal("report contract mismatch")}
}
func TestACPTaskRejectsUnmappedInputs(t *testing.T){
    for _,input:=range []string{`{"text":""}`,`{"text":"x","executable":"/bad"}`,`{"text":"x","attachments":[{}]}`,`{"text":"x"} {}`}{
        if _,err:=acpTaskPrompt(strings.NewReader(input));err==nil{t.Fatal("unsafe input accepted")}
    }
}
