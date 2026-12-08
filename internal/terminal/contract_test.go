package terminal

import (
    "bytes"
    "encoding/base64"
    "encoding/json"
    "os"
    "reflect"
    "testing"
)

func TestSharedJSContract(t *testing.T){
    data,err:=os.ReadFile("testdata/terminal-contract.json");if err!=nil{t.Fatal(err)}
    var corpus struct{Version int;Scenarios []struct{Name string;MaxBytes int;Steps []struct{Op string;ID string;Catalog string;Params json.RawMessage;Data string;AfterSeq uint64;Code int;Expect map[string]any;Error string}}}
    if err=json.Unmarshal(data,&corpus);err!=nil{t.Fatal(err)};if corpus.Version!=1{t.Fatal("unsupported corpus")}
    for _,scenario:=range corpus.Scenarios{t.Run(scenario.Name,func(t *testing.T){
        s,err:=New("[]",80,24,scenario.MaxBytes);if err!=nil{t.Fatal(err)}
        writes,owners:=[]string{},[]string{};readyEvents,exitEvents:=0,0;var pending *ToolCall
        for _,step:=range scenario.Steps{
            var result any;var events []Event;var err error
            var control ControlParams;if len(step.Params)>0{if err=json.Unmarshal(step.Params,&control);err!=nil{t.Fatal(err)}}
            switch step.Op{
            case "attach":var p OpenParams;if err=json.Unmarshal(step.Params,&p);err!=nil{t.Fatal(err)};catalog:=step.Catalog;if catalog==""{catalog="[]"};result,events,err=s.Attach(step.ID,catalog,p)
            case "acquire":result,events,err=s.Acquire(step.ID,control)
            case "release":result,events,err=s.Release(step.ID,control)
            case "input":var p struct{Data string};json.Unmarshal(step.Params,&p);var output bytes.Buffer;err=s.WriteInput(step.ID,control,p.Data,&output);if err==nil{writes=append(writes,output.String())}
            case "resize":var p struct{Cols,Rows int};json.Unmarshal(step.Params,&p);events,err=s.Resize(step.ID,control,p.Cols,p.Rows)
            case "detach":events=s.Detach(step.ID)
            case "read":result,err=s.Read(step.AfterSeq)
            case "output":var data []byte;data,err=base64.StdEncoding.DecodeString(step.Data);if err==nil{events,err=s.Output(data)}
            case "ready":events=s.MarkReady()
            case "exit":events=s.Exit(step.Code,"")
            case "tool-start":pending,err=s.BeginTool();if err==nil{owners=append(owners,pending.AttachmentID())}
            case "tool-finish":pending.Complete()
            case "snapshot":
                snap:=s.Snapshot();replay,_:=s.Read(0);frames:=[]map[string]any{}
                for _,f:=range replay.Frames{frames=append(frames,map[string]any{"seq":f.Seq,"data":f.Data,"cols":f.Cols,"rows":f.Rows})}
                var controller any;if snap.Controller!=""{controller=snap.Controller}
                result=map[string]any{"attachments":snap.Attachments,"controller":controller,"epoch":snap.Epoch,"finished":snap.Finished,"pendingTools":snap.PendingTools,"writes":writes,"toolOwners":owners,"readyEvents":readyEvents,"exitEvents":exitEvents,"frames":frames}
            default:t.Fatal("unsupported corpus operation",step.Op)
            }
            for _,event:=range events{if event.Kind=="ready"{readyEvents++};if event.Kind=="exit"{exitEvents++}}
            if step.Error!=""{if err==nil||err.Error()!=step.Error{t.Fatalf("%s: expected %s, got %v",step.Op,step.Error,err)};continue}
            if err!=nil{t.Fatalf("%s: %v",step.Op,err)}
            if step.Expect!=nil{
                encoded,err:=json.Marshal(result);if err!=nil{t.Fatal(err)};var got map[string]any;if err=json.Unmarshal(encoded,&got);err!=nil{t.Fatal(err)}
                for key,want:=range step.Expect{if !reflect.DeepEqual(got[key],want){t.Fatalf("%s.%s: got %#v want %#v",step.Op,key,got[key],want)}}
            }
        }
    })}
}
