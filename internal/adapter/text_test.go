package adapter

import (
    "strings"
    "testing"
)

func TestTextCatalogueOnly(t *testing.T){
    var sent strings.Builder
    replies:="{\"id\":1,\"result\":{}}\n"+
        "{\"id\":2,\"result\":{\"data\":[{\"id\":\"gpt-6.4-astra\"}],\"nextCursor\":\"more\"}}\n"+
        "{\"id\":3,\"result\":{\"data\":[{\"id\":\"gpt-6.5-astra\"},{\"id\":\"gpt-6.6-astra\",\"hidden\":true}]}}\n"
    model,err:=CodexCatalogue(&sent,strings.NewReader(replies),AstraBaseline)
    if err!=nil||model!="gpt-6.5-astra"||strings.Contains(sent.String(),"thread/"){t.Fatal(model,err)}
    if _,err=Lookup("unknown").TextArgs("default","");err==nil{t.Fatal("unregistered adapter")}
    for _,kind:=range []string{"pi","opencode","codex"}{
        args,err:=Lookup(kind).TextArgs(AstraBaseline,"http://127.0.0.1:1000/v1")
        if err!=nil||strings.Contains(strings.Join(args," "),"resume"){t.Fatal(kind,err)}
    }
}

func TestRestrictedTextProtocol(t *testing.T){
    for _,kind:=range []string{"claude","Claude Code"}{
        d:=Lookup(kind)
        if d.System()||d.Text!=NoText{t.Fatal("unexpected Claude capabilities",kind)}
        if _,err:=d.LaunchInput("test",ModelInput{});err==nil{t.Fatal("reserved launch",kind)}
    }
    pi:="{\"type\":\"message_update\",\"assistantMessageEvent\":{\"type\":\"text_delta\",\"delta\":\"ok\"}}\n{\"type\":\"agent_end\"}\n"
    oc:="{\"type\":\"text\",\"part\":{\"text\":\"ok\"}}\n{\"type\":\"step_finish\"}\n"
    for kind,data:=range map[string]string{"pi":pi,"opencode":oc}{
        wrong:=pi;if data==pi{wrong=oc}
        var out strings.Builder
        read:=func(input string)error{
            return Lookup(kind).ReadTextEvents(strings.NewReader(input),func(s string)error{out.WriteString(s);return nil})
        }
        if read(data)!=nil||out.String()!="ok"{t.Fatal(kind,"missing text")}
        out.Reset()
        if read(wrong)==nil||read("{\"type\":\"tool_use\"}\n"+data)==nil||read("{\"type\":\"tool_execution_start\"}\n"+data)==nil||out.Len()!=0{t.Fatal(kind,"accepted foreign event or tool")}
    }
}
