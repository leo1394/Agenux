package terminalcli

import (
    "bytes"
    "encoding/json"
    "io"
    "strings"
    "unicode"
    "unicode/utf8"
)

// An application launches one stateless turn. No application may pass CLI
// options, resume a vendor session or inherit the native login profile.
func(c TerminalCLI)HasApplication()bool{
    _,ok:=c.ApplicationArgs("model")
    return ok
}

func(c TerminalCLI)ApplicationArgs(model string)([]string,bool){
    if model==""||strings.HasPrefix(model,"-")||strings.ContainsAny(model,"\x00\r\n"){return nil,false}
    switch c.Command{
    case "claude":return []string{"--print","--model",model,"--output-format","text","--tools","","--no-session-persistence","--strict-mcp-config","--mcp-config",`{"mcpServers":{}}`},true
    case "dsh":return []string{"headless","--patch","/model.yml","-"},true
    case "agy":return []string{"--model",model,"--input-format","stream-json","--output-format","stream-json"},true
    case "grok":return []string{"--model",model,"--output-format","plain","--tools","read_file","--max-turns","1","--prompt-file","/request"},true
    case "kimi":return []string{"--output-format","text","--prompt"},true
    case "codebuddy":return []string{"--model",model,"--print","--input-format","text","--output-format","text","--permission-mode","plan","--disallowedTools","Bash","Edit","Write","Task","WebFetch","WebSearch"},true
    case "zcode":return []string{"--mode","plan","--output-format","text","--prompt"},true
    }
    return nil,false
}

func(c TerminalCLI)Settings(model string)(string,string){
    if c.Command=="dsh"{
        data,_:=json.Marshal([]map[string]any{{"id":"agent-default-model","config":map[string]string{"provider":"deepseek-official","model":model}}})
        return "/model.yml",string(data)
    }
    if c.Command=="agy"{return "/home/.gemini/antigravity-cli/settings.json",`{"modelProvider":"gemini"}`}
    if c.Command=="zcode"{
        provider:=map[string]any{
            "providerId":"application","providerName":"Application",
            "config":map[string]any{
                "group":"standard-personal","personalModelIds":[]string{model},
                "access":map[string]string{"type":"api-key","apiKey":"proxy-managed"},
                "api":map[string]string{"type":"openai-chat-completions","baseUrl":"https://api.z.ai/api/paas/v4"},
            },
        }
        config:=map[string]any{
            "providerConfigRules":map[string]any{"providerRules":[]any{provider}},
            "modelConfigRules":map[string]any{"providerModelRules":[]any{},"manualProviderModelRules":[]any{}},
            "defaultModelSelection":map[string]string{"providerId":"application","modelId":model},
        }
        data,_:=json.Marshal(map[string]any{"schemaVersion":1,"config":config})
        return "/home/.zcode/v2/provider_config.json",string(data)
    }
    return "",""
}

func(c TerminalCLI)PromptFile()bool{return c.Command=="grok"}
func(c TerminalCLI)PromptArgument()bool{return c.Command=="kimi"||c.Command=="zcode"}

func(c TerminalCLI)ApplicationInput(prompt string)([]byte,bool){
    if c.PromptArgument()&&len(prompt)>=128<<10{return nil,false}
    if c.Command=="agy"{
        data,err:=json.Marshal(map[string]any{"event":"user","message":map[string]string{"content":prompt}})
        return append(data,'\n'),err==nil
    }
    return []byte(prompt+"\n"),true
}

// The deployment's credential gateway replaces the placeholder. The CLI and
// any processes it starts must never receive the upstream provider key.
func(c TerminalCLI)ApplicationEnv(model string)[]string{
    env:=[]string{"NO_COLOR=1","CI=1","TERM=dumb"}
    if c.DisableUpdate!=""{env=append(env,c.DisableUpdate)}
    switch c.Command{
    case "claude":return append(env,"ANTHROPIC_API_KEY=proxy-managed","CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
    case "dsh":return append(env,"DEEPSEEK_API_KEY=proxy-managed","DSH_PERMISSION_MODE=read-only")
    case "agy":return append(env,"GEMINI_API_KEY=proxy-managed")
    case "grok":return append(env,"XAI_API_KEY=proxy-managed")
    case "kimi":return append(env,"KIMI_MODEL_API_KEY=proxy-managed","KIMI_MODEL_NAME="+model)
    case "codebuddy":return append(env,"CODEBUDDY_API_KEY=proxy-managed")
    case "zcode":return env
    }
    return nil
}

func(c TerminalCLI)ApplicationReply(r io.Reader)(string,bool){
    const limit=128<<10
    max:=limit
    if c.Command=="agy"{max=4<<20}
    data,err:=io.ReadAll(io.LimitReader(r,int64(max+1)))
    if err!=nil||len(data)>max||!utf8.Valid(data){return "",false}
    reply:=string(data)
    if c.Command=="agy"{
        reply=""
        for _,line:=range bytes.Split(bytes.TrimSpace(data),[]byte("\n")){
            var e struct{
                Event string
                Result struct{Status,Response string}
            }
            if json.Unmarshal(line,&e)!=nil||reply!=""{return "",false}
            switch e.Event{
            case "init","step_update":continue
            case "result":
                if e.Result.Status!="SUCCESS"||e.Result.Response==""{return "",false}
                reply=e.Result.Response
            default:return "",false
            }
        }
    }
    if len(reply)>limit||strings.TrimSpace(reply)==""{return "",false}
    for _,r:=range reply{
        if unicode.IsControl(r)&&r!='\n'&&r!='\t'&&r!='\r'{return "",false}
    }
    return strings.TrimSuffix(reply,"\n"),true
}
