package main

import (
    "fmt"
    "os"
    "strings"

    "golang.org/x/term"
)

// Only public commands belong here. A blank entry separates related commands.
type helpEntry struct{
    name,description,usage string
}

type helpPage struct{
    commands []helpEntry
    examples []string
    note string
}

var helpPages=map[string]helpPage{
    "":{
        examples:[]string{"agenux session list","agenux --instance codex-main service status","agenux consumer init"},
        commands:[]helpEntry{
            {"init","Check the Linux host and prepare private deployment templates.",""},
            {"instance","Provision a system instance.","[command]"},
            {"https","Manage a system HTTPS Consumer.","[command]"},
            {"doctor","Check the local CLI and optional tools, or verify managed Linux services.",""},
            {},
            {"agent","Open the native agent CLI for an instance.","[-- AGENT_ARGS...]"},
            {"plugins","Manage Skill, MCP, App and Plugin entries.","[command]"},
            {"instances","List registered system or user instances.","[--json]\n--json --accessible\n--user [--json]"},
            {"session","Create, attach to and manage terminal sessions.","[command]"},
            {},
            {"consumer","Configure and run the HTTPS Router and Consumers.","[command]"},
            {"console","Run the separately installed agenux-console.","[command]"},
            {"mfa","Manage multi-factor authentication for an instance.","[command]"},
            {"runtime","Install and update agent runtimes.","[command]"},
            {"service","Control an instance and inspect its status or logs.","[command]"},
            {},
            {"deployment","Validate a deployment or generate service files.","[command]"},
            {"installation","Manage a system installation with a pinned plan.","[command]"},
            {},
            {"help","Show help for a command.","[command] [subcommand]"},
            {"upgrade","Upgrade the CLI, managed A2X and Discovery services on macOS and Linux, and Linux HTTPS Consumers.",""},
            {"version","Print the CLI version, release date and repository.",""},
        },
    },
    "upgrade":{note:"Run as the installation owner. System upgrades request sudo when\nneeded. Drain A2X and HTTPS sessions and tasks before upgrading."},
    "init":{examples:[]string{"sudo agenux init"},note:"Use the system installation under /usr/local. Existing files are preserved."},
    "instance":{commands:[]helpEntry{{"create","Create an isolated production instance and start its service.","NAME --agent pi|codex [--user LOGIN | --https-only] [--executable PATH] [--pi-entry PATH]"}}},
    "instance create":{examples:[]string{"sudo agenux instance create default --agent pi","sudo agenux instance create codex-main --agent codex --https-only"},note:"A2X uses the invoking sudo account by default and requires interactive MFA.\nUse --https-only to publish a runtime without SSH. Pi requires Bun."},
    "https":{commands:[]helpEntry{{"enable","Start an isolated HTTPS Consumer using a registered runtime.","--instance NAME [--gateway FILE] [--auth-file FILE] [--model ID] [--tags TAGS] [--replicas N] [--max-concurrent N] [--socket-group GROUP]"}}},
    "https enable":{examples:[]string{"sudo agenux https enable --instance codex-main --auth-file /etc/agenux/auth.json"},note:"Supply the Console gateway in /etc/agenux/gateway.json. Use root-owned 0600 files.\nPi requires --model. Codex defaults to /etc/agenux/auth.json."},
    "agent":{examples:[]string{"agenux --instance codex-main agent","agenux agent -- --help"}},
    "plugins":{
        commands:[]helpEntry{
            {"search","Search skills.sh, a GitHub skill directory or a marketplace.","QUERY [--marketplace OWNER/REPO] [--json]"},
            {"install","Install a skill, bundle or native configuration.","[-i NAME | --all] OWNER/REPO --skill NAME [--json]\n[-i NAME | --all] https://github.com/OWNER/REPO/tree/REF/PATH\n[-i NAME | --all] DIR [--type TYPE] [--json]\n[-i NAME | --all] https://github.com/OWNER/REPO#PLUGIN\n[-i NAME | --all] --type mcp --name NAME HTTPS_URL\n[-i NAME | --all] --type app APP_ID\n[-i NAME | --all] --type plugin --name NAME PACKAGE@VERSION"},
            {"list","List managed and native entries.","[-i NAME | --all] [--type TYPE] [--tree] [--json]"},
            {"info","Show components and revision.","[-i NAME | --all] NAME [--type TYPE] [--json]"},
            {"enable","Enable a managed entry.","[-i NAME | --all] NAME [--type TYPE] [--json]"},
            {"disable","Disable a managed entry.","[-i NAME | --all] NAME [--type TYPE] [--json]"},
            {"update","Update a GitHub skill or marketplace bundle.","[-i NAME | --all] NAME [--type TYPE] [--json]"},
            {"remove","Remove a managed entry.","[-i NAME | --all] NAME [--type TYPE] [--json]"},
        },
        examples:[]string{"sudo agenux plugins install -i default owner/repo --skill example","sudo agenux plugins list --all"},
        note:"Types: skill, mcp, app, plugin. Use sudo for system instances.\nOpen a new session after changes.",
    },
    "instances":{
        examples:[]string{"sudo agenux instances","agenux instances --json --accessible","agenux instances --user"},
        note:"Use --user for private Linux instances or --json --accessible for discovery.",
    },
    "session":{
        commands:[]helpEntry{
            {"new","Start a terminal session.","[--exclusive]"},
            {"list","List sessions for this instance.",""},
            {"history","Print available conversation history.","ID"},
            {"rename","Set a session title.","ID TITLE"},
            {"attach","Attach to a session by ID.","ID [--control]"},
            {"stop","Stop a session by ID.","ID"},
            {},
            {"discover","Find sessions available to import.",""},
            {"import","Import a discovered session.","CANDIDATE_ID"},
            {"external","List or attach to external terminals.","[command]"},
        },
        examples:[]string{"agenux session new --exclusive","agenux session attach ID --control"},
    },
    "session external":{
        commands:[]helpEntry{
            {"list","List external terminals.",""},
            {"attach","Attach to an external terminal.","TARGET_ID [--control]"},
        },
    },
    "console":{
        commands:[]helpEntry{
            {"init","Initialize the Console configuration.","[--config FILE] [--origin URL] [--console-url URL] [--redis-socket PATH]"},
            {"start","Start the Console in the foreground.","[--config FILE]"},
        },
        note:"Default configuration: ~/.config/agenux-console/issuer.json",
    },
    "consumer":{
        commands:[]helpEntry{
            {"init","Create private gateway.json and resource.json templates.","[--config FILE]"},
            {"bind","Bind the Router to a private Console using a one-time code.","--console https://HOST[:PORT] [--config FILE] [--code-stdin] [--replace]"},
            {"status","List local pools and check node credentials.","[--config FILE] [--json]"},
            {"rebind","Exchange a new code, verify the pool and retire its old node.","[--console URL] [--config FILE] [--code-stdin]"},
            {"migrate","Move an offline binding to this pool.","--from SOURCE [--config FILE]"},
            {"refresh","Rotate the node secret and reload its Console profile.","[--config FILE]"},
            {"unbind","Stop the pool and remove its node binding.","[--config FILE]"},
            {"restart","Restart the existing systemd pool and verify readiness.","[--config FILE]"},
            {"start","Start the Router and its Consumers in the foreground.","[--config FILE]"},
            {},
            {"router","Run a standalone Router.","--config FILE"},
            {"serve","Run a single Consumer.","--config FILE"},
        },
        examples:[]string{"agenux consumer init","agenux consumer start --config /etc/agenux/resource.json"},
        note:"For init, bind and start, --config selects the service file. Keep gateway.json\nin the same directory. Binding an existing gateway requires --replace.",
    },
    "consumer bind":{
        note:"Enter the code at the hidden prompt or pipe it with --code-stdin.\nUse rebind or --replace to change an existing binding.",
    },
    "mfa":{
        commands:[]helpEntry{
            {"enroll","Enroll MFA and preserve any existing key.",""},
            {"status","Show enrollment and activation status.",""},
            {"rotate","Replace the MFA key after confirmation.",""},
        },
    },
    "runtime":{
        commands:[]helpEntry{
            {"install","Install a runtime or search for skills and plugins.","[--agent pi] [-r FILE]\n--agent TYPE --dest ABS [--version VERSION]\n--search QUERY [--marketplace OWNER/REPO]"},
            {"status","Show releases in use and the automatic upgrade policy.",""},
            {"auto","Enable or pause automatic upgrades.","on|off"},
            {"upgrade","Check for updates or install a release.","[--check] [--version VERSION] [-r FILE]"},
            {"rollback","Use the previous release for future starts.",""},
        },
        examples:[]string{"agenux runtime install -r requirements.txt","agenux runtime upgrade --check"},
        note:"Production instances check every six hours. Pinning a version or rolling\nback pauses automatic upgrades.",
    },
    "runtime install":{note:"Executable types include opencode, codex, claude-code, deepseek-harness,\nantigravity, grok-build, kimi-code, codebuddy and zcode."},
    "service":{
        commands:[]helpEntry{
            {"start","Start the service and enable startup at boot.","[--all]"},
            {"stop","Stop temporarily or disable startup with --forever.","[--forever]"},
            {"restart","Restart with saved settings and MFA intact.",""},
            {"status","Show service, transport, startup and MFA settings.",""},
            {"logs","Read service logs or follow new entries.","[--follow]"},
        },
        examples:[]string{"agenux service status","agenux --instance codex-main service logs --follow"},
        note:"Use sudo to change system services. Private Linux instances use the\naccount's systemd manager.",
    },
    "deployment":{
        commands:[]helpEntry{
            {"preflight","Validate a production deployment.","--config ROOT_OWNED_JSON"},
            {"unit","Generate a systemd unit or launchd job.","--config ROOT_OWNED_JSON"},
            {"management-binding","Generate the instance management binding.","--config ROOT_OWNED_JSON"},
        },
    },
    "installation":{
        commands:[]helpEntry{
            {"preflight","Check the installation plan.","--plan ROOT_OWNED_JSON"},
            {"apply","Apply the installation plan.","--plan ROOT_OWNED_JSON"},
            {"recover","Recover an interrupted installation.","--plan ROOT_OWNED_JSON"},
            {"rollback","Roll back an installation.","--plan ROOT_OWNED_JSON"},
        },
    },
}

func helpColor(out *os.File)bool{
    _,disabled:=os.LookupEnv("NO_COLOR")
    return !disabled&&os.Getenv("TERM")!="dumb"&&term.IsTerminal(int(out.Fd()))
}

func renderHelp(path []string,color bool)(string,error){
    if len(path)>0&&path[0]=="skill"{path=append([]string{"plugins"},path[1:]...)}
    topic:=helpEntry{"agenux","Agenux manages AI agent instances, OpenSSH/A2X sessions and HTTPS services.","[--instance NAME] [command] [subcommand] [flags]"}
    key:=""
    for _,name:=range path{
        found:=false
        for _,entry:=range helpPages[key].commands{
            if name!=""&&entry.name==name{
                topic=entry
                found=true
                break
            }
        }
        if !found{return "",fmt.Errorf("unknown command %q for %s",name,topic.name)}
        if key!=""{key+=" "}
        key+=name
    }
    page:=helpPages[key]
    command:="agenux"
    if key!=""{command+=" "+key}
    var out strings.Builder
    fmt.Fprintf(&out,"%s\n\nUsage:\n",topic.description)
    for _,usage:=range strings.Split(topic.usage,"\n"){
        fmt.Fprintf(&out,"  %s\n",strings.TrimSpace(command+" "+usage))
    }
    if len(page.examples)>0{
        out.WriteString("\nExamples:\n")
        for _,example:=range page.examples{fmt.Fprintf(&out,"  %s\n",example)}
    }
    if len(page.commands)>0{
        out.WriteString("\nAvailable Commands:\n")
        width:=0
        for _,entry:=range page.commands{width=max(width,len(entry.name))}
        for _,entry:=range page.commands{
            if entry.name==""{out.WriteByte('\n');continue}
            name:=entry.name
            if color{name="\x1b[92m"+name+"\x1b[0m"}
            fmt.Fprintf(&out,"  %s%s%s\n",name,strings.Repeat(" ",width-len(entry.name)+2),entry.description)
        }
    }
    if page.note!=""{fmt.Fprintf(&out,"\n%s\n",page.note)}
    out.WriteString("\nFlags:\n")
    if key==""{
        out.WriteString("  -h, --help            Show help for agenux.\n")
        out.WriteString("  -v, --version         Print the CLI version.\n")
        out.WriteString("      --instance NAME   Select an instance (defaults to \"default\").\n")
    }else{
        fmt.Fprintf(&out,"  -h, --help   Show help for %s.\n",key)
    }
    if len(page.commands)>0{
        fmt.Fprintf(&out,"\nUse %q for more information about a command.\n",command+" [command] --help")
    }
    return out.String(),nil
}

// Only match an explicit help path. Preserve arguments passed to the native CLI.
func commandHelp(args []string)(bool,error){
    var path []string
    switch{
    case len(args)==0||args[0]=="--help"||args[0]=="-h":
    case args[0]=="help"&&(len(args)==1||args[1]!="--help"&&args[1]!="-h"):
        path=args[1:]
    case args[len(args)-1]=="--help"||args[len(args)-1]=="-h":
        if args[0]=="agent"&&len(args)>2{return false,nil}
        path=args[:len(args)-1]
    default:return false,nil
    }
    text,err:=renderHelp(path,helpColor(os.Stdout))
    if err==nil{_,err=fmt.Print(text)}
    return true,err
}
