package main

import (
    "errors"
    "fmt"
    "os"
    "path/filepath"
    "regexp"
)

const runtimeHelp = `Usage: agenux [--instance NAME] runtime COMMAND
  install [--agent pi] [-r requirements.txt]
  install --agent TYPE --dest ABS [--version VERSION]
  install --search QUERY [--marketplace OWNER/REPO]
  status | auto on|off | upgrade [--check] [--version VERSION] [-r FILE] | rollback

Executable types: opencode, codex, claude-code, deepseek-harness, antigravity, grok-build, kimi-code, codebuddy, zcode.
Production instances check automatically every six hours. A version pin or rollback pauses automatic upgrades.`

const commandHelp = `Usage: agenux [--instance NAME] COMMAND

  version | --version
  upgrade
  consumer serve --config FILE
  instances [--json] [--accessible]
  instances --user [--json]
  service start [--type subsystem|stdio] [--agent TYPE] [--mfa]
  service stop [--forever] | restart | status | logs [--follow]
  service uninstall (legacy only)
  deployment preflight|unit|management-binding --config ROOT_OWNED_JSON
  installation preflight|apply|recover|rollback --plan ROOT_OWNED_JSON
  mfa enroll | status | rotate
  runtime install [--agent pi] [-r requirements.txt] | agenux runtime install --agent TYPE --dest ABS [--version VERSION] | agenux runtime install --search QUERY [--marketplace OWNER/REPO]
  runtime status | auto on|off | upgrade [--check] [--version VERSION] [-r FILE] | rollback
  agent [ARGS...]
  session new [--exclusive] | list | attach ID [--control] | stop ID
  session discover | import CANDIDATE_ID
  session external list | attach TARGET_ID [--control]

Place --instance NAME before COMMAND; omitted means default. instances lists all registered instances.
--subsystem and --stdio are aliases for --type subsystem and --type stdio.
System service changes require sudo. Private Linux instances use the account's systemd manager.
For a registered user instance, use --instance NAME with service, mfa, agent or session.
Start without flags starts the registered service and enables boot startup.
Production installation changes use a pinned installation plan; legacy flags are refused.
Stop is temporary; stop --forever also disables boot startup. Uninstall preserves data.
Legacy installation flags configure MFA. Registered start/restart preserve saved MFA.
MFA enroll preserves an existing key. Only mfa rotate replaces it.
Use --help after service or mfa for deployment options.
`

func commandArgs(args []string)([]string,error){
    if len(args)>0 && args[0]=="--instance" {
        if len(args)<3||!regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`).MatchString(args[1]){return nil,errors.New("usage: agenux --instance NAME COMMAND")}
        name:=args[1]
        if err:=os.Setenv("AGENUX_INSTANCE",name);err!=nil{return nil,err}
        args=args[2:]
        if name!="default" && args[0]!="service" && args[0]!="mfa" && args[0]!="agent" && os.Getenv("AGENUX_HOME")=="" {
            home,err:=os.UserHomeDir();if err!=nil{return nil,err}
            if err=os.Setenv("AGENUX_HOME",filepath.Join(home,".local","share","agenux-instances",name,"state"));err!=nil{return nil,err}
        }
    }
    if len(args)==1 && (args[0]=="version" || args[0]=="--version"){
        date:=versionDate;if version=="dev"{date="development build"}
        fmt.Printf("agenux version %s (%s)\n%s\n",version,date,repositoryURL)
        return nil,nil
    }
    if len(args)==0||args[0]=="--help"||args[0]=="help"||args[0]=="-h"{fmt.Print(commandHelp);return nil,nil}
    switch args[0] {
    case "runtime":
        if len(args)>=2&&(args[1]=="status"||args[1]=="upgrade"||args[1]=="rollback"||args[1]=="auto"){return args,nil}
        if len(args)==2&&(args[1]=="--help"||args[1]=="-h"){fmt.Println(runtimeHelp);return nil,nil}
        if len(args)<2||args[1]!="install"{return nil,errors.New(runtimeHelp)}
        if len(args)==3&&(args[2]=="--help"||args[2]=="-h"){fmt.Println(runtimeHelp);return nil,nil}
    case "install","pi","mfa-enroll":
        return nil,errors.New("removed command; use runtime install, agent, or mfa enroll (see agenux --help)")
    }
    return args,nil
}
