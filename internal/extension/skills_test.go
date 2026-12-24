package extension

import (
    "context"
    "crypto/sha1"
    "encoding/base64"
    "encoding/hex"
    "encoding/json"
    "fmt"
    "os"
    "path/filepath"
    "strings"
    "testing"
)
func repositoryFixture(t *testing.T,corrupt bool)GetJSON{
    t.Helper();data:=[]byte("---\nname: example\n---\nSynthetic skill.");h:=sha1.New();fmt.Fprintf(h,"blob %d%c",len(data),0);h.Write(data);digest:=hex.EncodeToString(h.Sum(nil))
    return func(ctx context.Context,address string,out any)error{var result any;switch{case strings.HasSuffix(address,"/org/repo"):result=map[string]any{"default_branch":"main"};case strings.Contains(address,"/git/trees/"):result=map[string]any{"sha":strings.Repeat("a",40),"tree":[]any{map[string]any{"path":"skills/example/SKILL.md","type":"blob","mode":"100644","sha":digest,"size":len(data)}}};case strings.Contains(address,"/git/blobs/"):payload:=data;if corrupt{payload=append([]byte{},data...);payload[0]='x'};result=map[string]any{"encoding":"base64","content":base64.StdEncoding.EncodeToString(payload)};default:t.Fatal("unexpected endpoint")};raw,_:=json.Marshal(result);return json.Unmarshal(raw,out)}
}
func TestSkillInstallDigestIdempotenceAndSymlinkRefusal(t *testing.T){
    home:=t.TempDir();os.Chmod(home,0700);get:=repositoryFixture(t,false)
    if _,e:=Install(context.Background(),home,"example","org/repo",get);e!=nil{t.Fatal(e)};paths,e:=Installed(home);if e!=nil||len(paths)!=1{t.Fatal(paths,e)}
    noFetch:=func(context.Context,string,any)error{t.Fatal("idempotent install fetched");return nil};if _,e=Install(context.Background(),home,"example","org/repo",noFetch);e!=nil{t.Fatal(e)}
    if _,e=Install(context.Background(),home,"example","other/repo",get);e==nil{t.Fatal("source collision accepted")}
    os.Remove(filepath.Join(paths[0],"SKILL.md"));os.Symlink("/etc/passwd",filepath.Join(paths[0],"SKILL.md"));if _,e=Installed(home);e==nil{t.Fatal("skill link accepted")}
}
func TestSkillCorruptBlobNeverPublished(t *testing.T){home:=t.TempDir();os.Chmod(home,0700);if _,e:=Install(context.Background(),home,"example","org/repo",repositoryFixture(t,true));e==nil{t.Fatal("blob hash ignored")};if _,e:=os.Lstat(filepath.Join(home,"installed-skills/example"));!os.IsNotExist(e){t.Fatal("partial published")}}
func TestSkillSearchFiltersAndBounds(t *testing.T){get:=func(_ context.Context,address string,out any)error{if !strings.Contains(address,"q=hello-world"){t.Fatal(address)};return json.Unmarshal([]byte(`{"skills":[{"skillId":"example","source":"org/repo"},{"skillId":"example","source":"org/repo"},{"skillId":"../bad","source":"org/repo"}]}`),out)};rows,e:=Search(context.Background(),"hello world",get);if e!=nil||len(rows)!=1{t.Fatal(rows,e)};if _,e=Search(context.Background(),"bad\nquery",get);e==nil{t.Fatal("control character accepted")}}

func TestManagedTreeLink(t *testing.T){
    link:="https://github.com/org/repo/tree/v0.6.5/skills/example"
    ctx:=context.Background()
    fixture:=repositoryFixture(t,false)
    get:=func(ctx context.Context,address string,out any)error{
        if address=="https://api.github.com/repos/org/repo/contents/skills/example/SKILL.md?ref=v0.6.5"{return json.Unmarshal([]byte(`{"type":"file","path":"skills/example/SKILL.md"}`),out)}
        if !strings.Contains(address,"/git/trees/v0.6.5?")&&!strings.Contains(address,"/git/blobs/"){t.Fatal(address)}
        return fixture(ctx,address,out)
    }
    if rows,e:=Search(ctx,link,get);e!=nil||len(rows)!=1||rows[0].Name!="example"{t.Fatal(rows,e)}
    for _,agent:=range []string{"pi","opencode","codex"}{
        home:=t.TempDir()
        for _,action:=range []string{"install","list","update"}{
            req:=Request{Action:action,Type:"skill",Name:"example"}
            if action=="install"{req.Source=link}
            rows,e:=Plugins(ctx,home,agent,"",req,get)
            if e!=nil||len(rows)!=1||rows[0].Source!=link{t.Fatal(agent,action,rows,e)}
        }
    }
}
