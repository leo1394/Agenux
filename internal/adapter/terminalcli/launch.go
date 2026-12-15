package terminalcli

import (
    "regexp"
    "strings"
)

// Terminal-only adapters never infer a vendor conversation from "last".
// The binding identifies an Agenux terminal, not a vendor history record.
type TerminalCLI struct{
    Command,Subcommand,DisableUpdate string
    Package,Cask,Entry string
    ReleaseCandidates bool
    ManifestDir string
}

func ClaudePackage(os,arch string)(string,string,string){
    if os!="darwin"&&os!="linux"||arch!="arm64"&&arch!="x64"{return "","",""}
    return "@anthropic-ai/claude-code-"+os+"-"+arch,"","package/claude"
}

// Unified Grok reports the managed binary version and a separate public
// version. Only discard the second number for the recognized build banner.
var unifiedBanner=regexp.MustCompile(`^grok ([0-9]+\.[0-9]+\.[0-9]+) \([0-9a-f]+, public [0-9]+\.[0-9]+\.[0-9]+\) \[unified\]$`)

func(c TerminalCLI)VersionBanner(raw string)string{
    if c.Command=="grok"{
        if match:=unifiedBanner.FindStringSubmatch(strings.TrimSpace(raw));match!=nil{return match[1]}
    }
    return raw
}

func(c TerminalCLI)Arguments()[]string{
    if c.Subcommand!=""{return []string{c.Subcommand}}
    return nil
}

// The runtime validates the returned origin against the authenticated
// package metadata before downloading and checking the artifact digest.
func(c TerminalCLI)ReleaseURL(version,build,system,cpu string)(string,bool){
    arch:="arm64";if cpu=="amd64"{arch="x64"}
    var expected string
    switch c.Cask{
    case "grok-build":
        if build!=""{return "",false}
        platform:=system;if system=="darwin"{platform="macos"}
        machine:="aarch64";if cpu=="amd64"{machine="x86_64"}
        expected="https://x.ai/cli/unified/agent-host-"+version+"-"+platform+"-"+machine
        return expected,true
    case "antigravity-cli":
        if build==""||strings.Trim(build,"0123456789")!=""{return "",false}
        platform:=system;if system=="darwin"{platform="mac"}
        folder:=arch;if folder=="arm64"{folder="arm"}
        expected="https://storage.googleapis.com/antigravity-public/antigravity-cli/"+version+"-"+build+"/"+system+"-"+folder+"/cli_"+platform+"_"+arch+".tar.gz"
    default:return "",false
    }
    return expected,false
}
