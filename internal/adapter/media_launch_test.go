package adapter

import (
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/session"
    "bytes"
    "encoding/base64"
    "encoding/json"
    "io"
    "slices"
    "strings"
    "testing"
)

func TestNativeMediaLaunch(t *testing.T){
    turns:=[]session.TextTurn{{Status:"running",Input:"inspect",Attachments:[]string{"first","second"}}}
    files:=make([]attachment.File,2)
    for i,kind:=range []string{"image/png","image/jpeg"}{
        data:=[]byte("private-"+kind)
        files[i]=attachment.File{Metadata:attachment.Metadata{ID:turns[0].Attachments[i],MediaType:kind,Size:len(data),SHA256:attachment.Digest(data)},Data:data}
    }
    for _,name:=range []string{"pi","opencode"}{
        d:=Lookup(name)
        input,err:=d.PrepareInput(turns,files);if err!=nil{t.Fatal(err)}
        {
            plan,e:=d.LaunchInput("test/model",input);if e!=nil{t.Fatal(e)}
            if plan.Args[0]!=plan.Executable||(plan.Packages!="")!=(name=="pi"){t.Fatal("unexpected sandbox mounts")}
            if strings.Contains(strings.Join(plan.Args," "),"private-"){t.Fatal("bytes in arguments")}
            raw,e:=io.ReadAll(plan.Stdin);if e!=nil{t.Fatal(e)}
            if name=="pi"{
                var req struct{Type,Message string;Images []TurnImage}
                if !plan.RPC||!slices.Contains(plan.Args,"rpc")||slices.Contains(plan.Args,"-p")||!slices.Contains(plan.Args,"--no-tools")||
                    json.Unmarshal(raw,&req)!=nil||req.Type!="prompt"||!strings.Contains(req.Message,"inspect")||len(req.Images)!=2{t.Fatal("invalid RPC plan")}
                for i,image:=range req.Images{
                    if image.MIME!=files[i].MediaType||image.Data!=base64.StdEncoding.EncodeToString(files[i].Data){t.Fatal("wrong image")}
                }
            }else{
                if plan.RPC||!slices.Contains(plan.Args,"--title")||len(plan.Files)!=2||!bytes.Contains(raw,[]byte("inspect"))||bytes.Contains(raw,[]byte("private-")){t.Fatal("invalid file plan")}
                for i,path:=range []string{"/home/attachment-0.png","/home/attachment-1.jpg"}{
                    if plan.Files[i].Path!=path||!slices.Contains(plan.Args,path)||!bytes.Equal(plan.Files[i].Data,files[i].Data){t.Fatal("wrong file")}
                }
            }
        }
    }
}

func TestPiRPCStopsAtEndAndRejectsErrors(t *testing.T){
    d:=Lookup("pi")
    emit:=func(string)error{return nil}
    for _,bad:=range []string{`{"type":"response","command":"prompt","success":false}`,`{"type":"message_end","message":{"role":"assistant","stopReason":"error"}}`,`{"type":"tool_execution_start"}`}{
        if err:=d.ReadApplicationEvents(strings.NewReader(bad+"\n{\"type\":\"agent_end\"}\n"),true,emit);err==nil{t.Fatal("error ignored")}
    }
    if err:=d.ReadApplicationEvents(strings.NewReader("{\"type\":\"agent_end\"}\nnot another event"),true,emit);err!=nil{t.Fatal(err)}
}
