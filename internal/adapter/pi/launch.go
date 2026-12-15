package pi

import "path/filepath"

func SessionArgs(entry,bridge,root,principal,sid,id string)[]string{
    return []string{entry,"-e",bridge,"--session",filepath.Join(root,principal,sid,id)}
}

func ApplicationArgs(model string,rpc bool)[]string{
    mode:="json";if rpc{mode="rpc"}
    args:=[]string{"--mode",mode,"--no-session","--no-tools","--no-extensions","--no-skills","--no-prompt-templates","--no-context-files","--model",model}
    if !rpc{args=append(args,"-p")}
    return args
}

const CLIPath="@earendil-works/pi-coding-agent/dist/bundle/cli.js"

func Sandbox(model string,rpc bool)(string,string,[]string,[][2]string){
    args:=append([]string{"/bun","/packages/"+CLIPath},ApplicationArgs(model,rpc)...)
    return "/bun","/packages",args,[][2]string{{"PI_SKIP_VERSION_CHECK","1"},{"PI_CODING_AGENT_DIR","/home/.pi"}}
}
