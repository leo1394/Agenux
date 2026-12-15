package adapter

import (
    "agenux-cli/internal/adapter/codex"
    "agenux-cli/internal/adapter/opencode"
    "agenux-cli/internal/adapter/pi"
)

// TextMode is a separate capability. It never implies PTY, tools or grants.
type TextMode uint8
const (
    NoText TextMode = iota
    TextPi
    TextOpenCode
    TextCodex
    TextHeadless
)

// TextArgs returns only arguments for a trusted, non-interactive profile.
// Model and endpoint come from the deployment or the sandbox, never a message.
func(d Definition)TextArgs(model,url string)([]string,error){
    if model==""{return nil,ErrProfile}
    switch d.Text{
    case TextPi:
        return pi.ApplicationArgs(model,false),nil
    case TextOpenCode:
        return opencode.ApplicationArgs(model),nil
    case TextHeadless:
        if args,ok:=d.CLI.ApplicationArgs(model);ok{return args,nil}
        return nil,ErrProfile
    case TextCodex:
        if !ValidAstra(model)||url==""{return nil,ErrProfile}
        return codex.ApplicationArgs(model,url),nil
    }
    return nil,ErrProfile
}

