package main

import (
    "agenux-cli/internal/extension"
    "text/tabwriter"
    "strings"
    "testing"
)

func TestSkillArguments(t *testing.T){
    o,err:=parsePlugin(strings.Fields("install -i opencode-main org/repo --skill example --json"),"")
    if err!=nil||o.instance!="opencode-main"||o.request.Source!="org/repo"||o.request.Name!="example"||!o.json{t.Fatal(o,err)}
    o,err=parsePlugin(strings.Fields("install --all ./example"),"")
    if err!=nil||!o.all||o.local!="./example"{t.Fatal(o,err)}
    for _,args:=range []string{"list -i ../bad","remove --all -i default foo","update","list --skill foo","install -i","search --all foo","install --skill foo","remove foo bar"}{
        if _,err:=parsePlugin(strings.Fields(args),"");err==nil{t.Fatal(args)}
    }
    if _,err:=parsePlugin([]string{"list","--all"},"default");err==nil{t.Fatal("conflicting global selector")}
}

func TestPluginArguments(t *testing.T){
    for _,item:=range []struct{args,kind,name string}{
        {"install --type MCP --name docs https://example.org","mcp","docs"},
        {"install --type App connector_docs","app","connector_docs"},
        {"install https://github.com/org/repo#tools","plugin","tools"},
        {"list --all --tree --type Skill","skill",""},
        {"info --type plugin tools@market","plugin","tools@market"},
    }{
        o,e:=parsePlugin(strings.Fields(item.args),"")
        if e!=nil||o.request.Type!=item.kind||o.request.Name!=item.name{t.Fatal(o,e)}
    }
    for _,args:=range []string{"list --type mcp-app","remove --tree example","install --type plugin --skill foo org/repo","enable --type missing foo"}{
        if _,e:=parsePlugin(strings.Fields(args),"");e==nil{t.Fatal(args)}
    }
}

func TestPluginTable(t *testing.T){
    var out strings.Builder
    rows:=[]pluginRow{}
    for _,kind:=range []string{"skill","plugin","mcp","app"}{
        p:=extension.Plugin{Type:kind,Origin:"managed",Status:"enabled"}
        p.Name=kind+"-example";p.Source="local"
        if kind=="plugin"{p.Components=[]extension.Component{{Name:"embedded",Type:"skill"}}}
        rows=append(rows,pluginRow{"opencode-main","opencode",p})
    }
    if err:=writePlugins(tabwriter.NewWriter(&out,0,0,2,' ',0),rows,true,false);err!=nil{t.Fatal(err)}
    for _,label:=range []string{"Skill","Plugin","MCP","App","└── embedded"}{if !strings.Contains(out.String(),label){t.Fatal(out.String())}}
    if strings.Contains(out.String(),"MCP App"){t.Fatal(out.String())}
    lines:=strings.Split(out.String(),"\n")
    for _,line:=range lines[1:]{if strings.Contains(line,"managed")&&strings.Index(line,"managed")!=strings.Index(lines[0],"ORIGIN"){t.Fatal(out.String())}}
}

func TestPluginGitHubDirectory(t *testing.T){
    link:="https://github.com/leo1394/homebrew-janus/tree/v0.6.5/pkg/cli/skills/janus-confidential"
    o,e:=parsePlugin([]string{"install","--all",link},"")
    if e!=nil||o.local!=""||o.request.Type!="skill"||o.request.Name!="janus-confidential"||o.request.Source!=link{t.Fatal(o,e)}
    for _,bad:=range []string{link+"/../x",link+"?q=x","https://example.com/skill"}{
        if _,e=parsePlugin([]string{"install",bad},"");e==nil{t.Fatal(bad)}
    }
}
