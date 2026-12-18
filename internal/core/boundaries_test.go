package core

import (
    "agenux-cli/internal/adapter"
    "go/ast"
    "go/parser"
    "go/token"
    "io/fs"
    "os"
    "path/filepath"
    "strconv"
    "strings"
    "testing"
)

// Check every build target, including files excluded by the current OS.
// Adding a production package requires an explicit list of allowed imports.
func TestModuleBoundaries(t *testing.T){
    mod,err:=os.ReadFile("../../go.mod");if err!=nil{t.Fatal(err)}
    if strings.Contains(string(mod),"agenux-console")||strings.Contains(string(mod),"agenux-auth"){t.Fatal("Agenux must build independently of Console")}
    if strings.Contains(string(mod),"github.com/redis/"){t.Fatal("Redis belongs to Console")}
    rules:=map[string]string{
        "transport/a2x":"",
        "consumerstats":"",
        "scheduler":"consumerstats",
        "transport/https":"consumerstats attachment core identity session consumersecurity store",
        "runtime":"adapter execution/process identity platform",
        "execution/process":"adapter platform",
        "identity":"store",
        "task":"attachment identity store",
        "session":"identity store",
        "multimedia":"attachment",
        "attachment":"",
        "attachment/storage":"attachment store",
        "adapter":"consumerstats adapter/codex adapter/opencode adapter/pi adapter/terminalcli attachment identity session store",
        "adapter/pi":"",
        "adapter/codex":"",
        "adapter/opencode":"",
        "adapter/terminalcli":"",
        "execution":"consumerstats attachment adapter multimedia execution/process extension identity platform runtime session task terminal",
        "core":"scheduler consumerstats adapter attachment attachment/storage execution identity session store task terminal transport/a2x",
        "deployment":"execution identity",
        "extension":"","platform":"","store":"","supervisor":"","terminal":"","consumersecurity":"",
        "cmd/agenux":"consumersecurity adapter core deployment execution extension identity runtime supervisor task transport/a2x transport/https",
        "cmd/agenux-exec":"execution",
        "cmd/agenux-install":"deployment",
        "cmd/agenux-state-check":"adapter session task",
    }
    agents:=map[string]bool{}
    for _,kind:=range adapter.SystemTypes(){agents[kind]=true}
    seen:=map[string]bool{}
    for _,tree:=range []string{"internal","cmd","consumersecurity"}{
        err:=filepath.WalkDir(filepath.Join("../..",tree),func(file string,entry fs.DirEntry,err error)error{
            if err!=nil{return err}
            if entry.IsDir()||!strings.HasSuffix(file,".go")||strings.HasSuffix(file,"_test.go"){return nil}
            rel,err:=filepath.Rel("../..",filepath.Dir(file));if err!=nil{return err}
            dir:=strings.TrimPrefix(filepath.ToSlash(rel),"internal/")
            allowed,ok:=rules[dir];if !ok{t.Errorf("unreviewed package %s",dir)}
            seen[dir]=true
            mode:=parser.ImportsOnly
            if dir=="core"||strings.HasPrefix(dir,"transport/"){mode=parser.SkipObjectResolution}
            files:=token.NewFileSet()
            f,err:=parser.ParseFile(files,file,nil,mode)
            if err!=nil{return err}
            if mode!=parser.ImportsOnly{
                ast.Inspect(f,func(n ast.Node)bool{
                    literal,ok:=n.(*ast.BasicLit);if !ok||literal.Kind!=token.STRING{return true}
                    value,_:=strconv.Unquote(literal.Value)
                    if agents[value]{t.Errorf("%s: select %q via the adapter registry",files.Position(n.Pos()),value)}
                    if dir=="core"&&value=="jsonrpc"{t.Errorf("%s: JSON-RPC envelopes belong to transport",files.Position(n.Pos()))}
                    return true
                })
            }
            for _,spec:=range f.Imports{
                path,internal:=strings.CutPrefix(strings.Trim(spec.Path.Value,"\""),"agenux-cli/")
                if path=="agenux-console"||strings.HasPrefix(path,"agenux-console/")||path=="agenux-auth"||strings.HasPrefix(path,"agenux-auth/"){t.Errorf("%s imports Console",file)}
                path=strings.TrimPrefix(path,"internal/")
                if internal&&!strings.Contains(" "+allowed+" "," "+path+" "){t.Errorf("%s imports %s",file,path)}
            }
            return nil
        })
        if err!=nil{t.Fatal(err)}
    }
    for dir:=range rules{if !seen[dir]{t.Errorf("missing package %s",dir)}}
}
