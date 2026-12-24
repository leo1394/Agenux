package extension

import (
    "context"
    "encoding/json"
    "os"
    "path/filepath"
    "strings"
    "testing"
)

func pluginHome(t *testing.T)string{
    t.Helper()
    h:=t.TempDir()
    if err:=os.Chmod(h,0700);err!=nil{t.Fatal(err)}
    return h
}
func pluginRun(t *testing.T,home,agent string,r Request)[]Plugin{
    t.Helper()
    rows,err:=Plugins(context.Background(),home,agent,"",r,repositoryFixture(t,false))
    if err!=nil{t.Fatal(r.Action,err)}
    return rows
}
func TestPluginLifecycle(t *testing.T){
    for _,c:=range []struct{agent,kind,name,source string}{
        {"pi","skill","example","org/repo"},
        {"pi","plugin","example","pkg@1.2.3"},
        {"opencode","plugin","example","@org/pkg@1.2.3"},
        {"opencode-xdg","mcp","example","https://example.org/mcp"},
        {"codex","mcp","example","https://example.org/mcp"},
        {"codex","app","connector_example","connector_example"},
    }{
        t.Run(c.agent+"-"+c.kind,func(t *testing.T){
            h:=pluginHome(t)
            run:=func(r Request)[]Plugin{return pluginRun(t,h,c.agent,r)}
            run(Request{Action:"install",Type:c.kind,Name:c.name,Source:c.source})
            for _,step:=range []struct{action,status string}{{"info","enabled"},{"disable","disabled"},{"enable","enabled"},{"remove","removed"}}{
                rows:=run(Request{Action:step.action,Name:c.name})
                if len(rows)!=1||rows[0].Status!=step.status||rows[0].Type!=c.kind{t.Fatal(rows)}
                current:=run(Request{Action:"list",Type:c.kind})
                if step.status=="removed"{if len(current)!=0{t.Fatal(current)}}else if len(current)!=1||current[0].Status!=step.status{t.Fatal(current)}
            }
        })
    }
}

func TestPluginNativeAndManaged(t *testing.T){
    h:=pluginHome(t)
    dir,err:=checkedDir(h,true,".codex");if err!=nil{t.Fatal(err)}
    path:=filepath.Join(dir,"config.toml")
    original:="# untouched\n[mcp_servers.docs]\nurl = \"https://private.example.org\"\n[apps.connector_docs]\nenabled = false\n[plugins.\"docs@market\"]\nenabled = true\n"
    if err=os.WriteFile(path,[]byte(original),0600);err!=nil{t.Fatal(err)}
    run:=func(r Request)[]Plugin{return pluginRun(t,h,"codex",r)}
    run(Request{Action:"install",Name:"docs",Type:"app",Source:"docs"})
    all:=run(Request{Action:"list"})
    raw,_:=json.Marshal(all)
    if len(all)!=4||strings.Contains(string(raw),"private.example.org"){t.Fatal("inventory or redaction")}
    for _,r:=range []Request{{Action:"remove",Name:"docs"},{Action:"remove",Name:"docs",Type:"mcp"},{Action:"install",Type:"mcp",Name:"docs",Source:"https://other.example.org"}}{
        if _,err=Plugins(context.Background(),h,"codex","",r,nil);err==nil{t.Fatal("accepted unsafe operation",r)}
    }
    run(Request{Action:"remove",Name:"docs",Type:"app"})
    after,err:=os.ReadFile(path);if err!=nil||string(after)!=original{t.Fatal("native configuration modified",err)}
}

func TestPluginBundleAndLegacy(t *testing.T){
    src:=pluginHome(t)
    if err:=os.WriteFile(filepath.Join(src,"plugin.json"),[]byte(`{"name":"tools","skills":"./skills/"}`),0600);err!=nil{t.Fatal(err)}
    for _,name:=range []string{"lint","review"}{
        dir,err:=checkedDir(src,true,"skills",name);if err!=nil{t.Fatal(err)}
        if err=os.WriteFile(filepath.Join(dir,"SKILL.md"),[]byte("---\nname: "+name+"\ndescription: Example\n---\nBody"),0600);err!=nil{t.Fatal(err)}
    }
    r,err:=Local(src);if err!=nil{t.Fatal(err)}
    for _,agent:=range []string{"pi","opencode","codex"}{
        h:=pluginHome(t)
        run:=func(r Request)[]Plugin{return pluginRun(t,h,agent,r)}
        if _,err=Manage(context.Background(),h,agent,Request{Action:"install",Name:"example",Source:"org/repo"},repositoryFixture(t,false));err!=nil{t.Fatal(err)}
        rows:=run(r)
        if len(rows)!=1||len(rows[0].Components)!=2||rows[0].Type!="plugin"{t.Fatal(rows)}
        if len(run(Request{Action:"list",Type:"skill"}))!=1{t.Fatal("legacy skill missing")}
        if agent=="pi"{if dirs,e:=Installed(h);e!=nil||len(dirs)!=3{t.Fatal(dirs,e)}}
        run(Request{Action:"disable",Name:"tools"})
        if agent=="pi"{if dirs,e:=Installed(h);e!=nil||len(dirs)!=1{t.Fatal(dirs,e)}}
        run(Request{Action:"remove",Name:"tools"})
    }
}

func TestPluginJSONCReadOnly(t *testing.T){
    h:=pluginHome(t)
    dir,err:=checkedDir(h,true,"opencode");if err!=nil{t.Fatal(err)}
    path:=filepath.Join(dir,"opencode.jsonc")
    raw:=[]byte("{\n// comment\n\"mcp\":{\"docs\":{\"enabled\":false}},\n}")
    if err=os.WriteFile(path,raw,0600);err!=nil{t.Fatal(err)}
    rows:=pluginRun(t,h,"opencode-xdg",Request{Action:"list"})
    if len(rows)!=1||rows[0].Status!="disabled"{t.Fatal(rows)}
    if _,err=Plugins(context.Background(),h,"opencode-xdg","",Request{Action:"install",Type:"mcp",Name:"other",Source:"https://example.org"},nil);err==nil{t.Fatal("modified JSONC")}
}

func TestCodexPluginComponents(t *testing.T){
    h:=pluginHome(t)
    root,err:=checkedDir(h,true,".codex","plugins","cache","store","tools","1.0.0");if err!=nil{t.Fatal(err)}
    for path,data:=range map[string]string{
        filepath.Join(h,".codex","config.toml"):"[plugins.\"tools@store\"]\nenabled = true\n",
        filepath.Join(root,".app.json"):`{"apps":{"docs":{"id":"connector_docs"}}}`,
        filepath.Join(root,".mcp.json"):`{"mcpServers":{"search":{"url":"https://example.org"}}}`,
    }{if err=os.WriteFile(path,[]byte(data),0600);err!=nil{t.Fatal(err)}}
    rows:=pluginRun(t,h,"codex",Request{Action:"info",Name:"tools@store"})
    if len(rows)!=1||len(rows[0].Components)!=2||rows[0].Components[0].Type!="app"||rows[0].Components[1].Type!="mcp"{t.Fatal(rows)}
}
