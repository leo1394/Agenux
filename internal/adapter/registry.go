package adapter

import (
    "agenux-cli/internal/adapter/codex"
    "agenux-cli/internal/adapter/opencode"
    "agenux-cli/internal/adapter/pi"
    "agenux-cli/internal/adapter/terminalcli"
    "path/filepath"
    "regexp"
    "slices"
)

// Definitions are compiled in. Callers receive a copy, never a mutable registry
// or an executable supplied by a client or a user registration.
type Definition struct {
    Type string
    CLI TerminalCLI
    Text TextMode
    protocol NativeProtocol
    Package BridgePackage
    Imports,External,Tasks,ClientTools,Skills bool
    ConfigKey,ConfigDir string
    BinaryPackage func(string,string)(string,string,string)
    Companion string
    VersionPrefix string
    user userAdapter
    validID func(string)bool
    arguments func(Profile,string,string,string)[]string
}
// TerminalOnly describes native A2X session semantics only.
func(d Definition)TerminalOnly()bool{return d.CLI.Command!=""}
func(d Definition)ExecutableRuntime()bool{return d.BinaryPackage!=nil||d.TerminalOnly()}
func(d Definition)System()bool{return d.arguments!=nil}
func(d Definition)CreatesSession()bool{return d.Protocol()==SessionAPI||d.Protocol()==ThreadProtocol}
func(d Definition)ConfigPath(p Profile,principal string)string{
    if d.ConfigKey==""{return ""}
    return d.ConfigKey+"="+filepath.Join(p.DataRoot,principal,d.ConfigDir)
}
func(d Definition)ValidID(id string)bool{return d.validID!=nil&&d.validID(id)}
func(d Definition)Arguments(p Profile,principal,sid,id string)([]string,error){
    if p.Type!=d.Type||!d.System()||!d.ValidID(id)||d.TerminalOnly()&&sid!=id{return nil,ErrNative}
    return d.arguments(p,principal,sid,id),nil
}
func registry(entries ...Definition)map[string]Definition{
    result:=map[string]Definition{}
    for _,d:=range entries{
        pkg:=d.Package
        if d.UsesBridge()&&(pkg.Requirement==""||pkg.Name==""||pkg.Registry==""||pkg.Entry==""||pkg.InstallArgs==nil||pkg.Compatible==nil||pkg.History==nil||pkg.ProbeEnvironment==nil||pkg.ProbeArgs==nil||pkg.Verify==nil){panic("missing bridge package contract")}
        if d.Type==""||result[d.Type].Type!=""||!d.System()||d.validID==nil||d.Application().Mode==Disabled||
            d.UsesBridge()==d.ExecutableRuntime()||
            d.TerminalOnly()!=(d.Text==TextHeadless)||
            d.TerminalOnly()&&(d.CreatesSession()||!d.CLI.HasApplication()||d.Imports||d.External||d.user==nil)||
            d.protocol>ThreadProtocol||d.TerminalOnly()!=(d.protocol==TerminalProtocol)||d.External&&d.Protocol()!=SessionAPI||
            d.ClientTools&&!d.UsesBridge()||d.Skills&&d.TerminalOnly()||d.Protocol()==ThreadProtocol&&(d.ConfigKey==""||d.ConfigDir==""||d.Imports){
            panic("invalid built-in agent registration")
        }
        // Native delegation is the same adapter contract in another execution realm.
        // Deployment and a live grant still decide whether that realm is available.
        d.Tasks=d.System()
        result[d.Type]=d
    }
    return result
}
func SystemTypes()[]string{
    var kinds []string
    for kind,d:=range builtins{if d.System(){kinds=append(kinds,kind)}}
    slices.Sort(kinds)
    return kinds
}
func Lookup(kind string)Definition{return builtins[kind]}
var threadUUID=regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[47][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
var builtins=registry(
    terminalCLI("claude-code",TerminalCLI{Command:"claude",DisableUpdate:"DISABLE_AUTOUPDATER=1"},terminalcli.ClaudePackage),
    terminalCLI("deepseek-harness",TerminalCLI{Command:"dsh",ReleaseCandidates:true,Subcommand:"tui",Package:"@deepseek-ai/dsh",Entry:"lib/bin.js"},nil),
    terminalCLI("antigravity",TerminalCLI{Command:"agy",Cask:"antigravity-cli",Entry:"antigravity",DisableUpdate:"AGY_CLI_DISABLE_AUTO_UPDATE=true"},nil),
    terminalCLI("grok-build",TerminalCLI{Command:"grok",Cask:"grok-build"},nil),
    terminalCLI("kimi-code",TerminalCLI{Command:"kimi",Package:"@moonshot-ai/kimi-code",Entry:"dist/main.mjs"},nil),
    terminalCLI("codebuddy",TerminalCLI{Command:"codebuddy",Package:"@tencent-ai/codebuddy-code",Entry:"bin/codebuddy"},nil),
    terminalCLI("zcode",TerminalCLI{Command:"zcode",ManifestDir:"/etc/agenux/releases/zcode",Entry:"zcode"},nil),
    Definition{Type:"pi",Text:TextPi,protocol:BridgeProtocol,Package:piPackagePlan(),Imports:true,ClientTools:true,Skills:true,
        validID:func(id string)bool{return id=="pi.jsonl"},
        arguments:func(p Profile,principal,sid,id string)[]string{
            args:=pi.SessionArgs(p.PiEntry,p.Bridge,p.DataRoot,principal,sid,id)
            return append(args,InstalledSkillArgs(p)...)
        }},
    Definition{Type:"opencode",Skills:true,Text:TextOpenCode,protocol:SessionAPI,Imports:true,External:true,
        BinaryPackage:opencode.BinaryPackage,
        validID:nativeID.MatchString,arguments:func(_ Profile,_,_,id string)[]string{return opencode.Resume(id)}},
    Definition{Type:"codex",Skills:true,Text:TextCodex,protocol:ThreadProtocol,ConfigKey:"CODEX_HOME",ConfigDir:".codex",user:codexUserPlan,
        BinaryPackage:codex.BinaryPackage,Companion:"codex-code-mode-host",VersionPrefix:"codex-cli ",validID:threadUUID.MatchString,
        arguments:func(_ Profile,_,_,id string)[]string{return codex.Resume(id)}},
)
