package extension

import (
    "context"
    "encoding/base64"
    "encoding/json"
    "os"
    "strings"
    "testing"
)

func TestMarketplaceSkillLinks(t *testing.T){
    files:=repositoryFixture(t,false)
    get:=func(ctx context.Context,address string,out any)error{
        if strings.HasSuffix(address,"/.claude-plugin/marketplace.json"){
            catalog:=`{"plugins":[{"name":"bundle","description":"Example collection","source":"./","skills":["./skills/example"]}]}`
            raw,_:=json.Marshal(map[string]string{"encoding":"base64","content":base64.StdEncoding.EncodeToString([]byte(catalog))})
            return json.Unmarshal(raw,out)
        }
        return files(ctx,address,out)
    }
    ctx:=context.Background()
    links,err:=SearchMarketplace(ctx,"org/repo","collection",get)
    if err!=nil || len(links)!=1{t.Fatal(links,err)}
    managed:=pluginHome(t)
    for _,action:=range []string{"install","update"}{
        rows,e:=Plugins(ctx,managed,"pi","",Request{Action:action,Name:"bundle",Type:"plugin",Source:links[0]},get)
        if e!=nil||len(rows)!=1||len(rows[0].Components)!=1||rows[0].Components[0].Name!="example"{t.Fatal(rows,e)}
    }
    for _,source:=range []string{links[0],"https://github.com/org/repo/tree/main/skills/example","https://github.com/org/repo#example"}{
        home:=t.TempDir();if err=os.Chmod(home,0700);err!=nil{t.Fatal(err)}
        paths,err:=InstallLink(ctx,home,source,source==links[0],get)
        if err!=nil || len(paths)!=1{t.Fatal(paths,err)}
        if _,err=os.Stat(paths[0]+"/SKILL.md");err!=nil{t.Fatal(err)}
    }
}
