package adapter

import (
    "agenux-cli/internal/adapter/terminalcli"
    "agenux-cli/internal/identity"
    "os"
    "path/filepath"
)

type TerminalCLI = terminalcli.TerminalCLI

func terminalCLI(kind string,cli TerminalCLI,binary func(string,string)(string,string,string))Definition{
    d:=Definition{Type:kind,CLI:cli,Text:TextHeadless,BinaryPackage:binary,validID:identity.ValidPrincipalID,
        arguments:func(_ Profile,_,_,_ string)[]string{
            return cli.Arguments()
        }}
    d.user=func(p UserProfile,sid string)(Plan,error){return d.terminalUserPlan(p,sid)}
    return d
}

func(d Definition)ConfigurationArgs(args []string)[]string{
    if len(args)==0&&d.CLI.Subcommand!=""{return []string{d.CLI.Subcommand}}
    return args
}

func(d Definition)LaunchEnvironment(base []string)[]string{
    env:=append([]string{},base...)
    if d.CLI.DisableUpdate!=""{env=append(env,d.CLI.DisableUpdate)}
    return env
}

func(d Definition)terminalUserPlan(p UserProfile,sid string)(Plan,error){
    bin:=filepath.Join(p.Root,p.Executable)
    plan:=Plan{Executable:bin,Directory:filepath.Join(p.Root,"work"),Session:sid}
    if sid!=""{
        plan.Directory=filepath.Join(p.Root,"sessions",sid)
        if err:=os.Mkdir(plan.Directory,0700);err!=nil&&!os.IsExist(err){return Plan{},err}
        if identity.OwnedPath(plan.Directory,os.ModeDir,true)!=nil{return Plan{},ErrProfile}
        plan.NativeID=sid
        args,err:=d.Arguments(Profile{Type:p.Type},"",sid,sid);if err!=nil{return Plan{},err}
        plan.Args=args
    }
    plan.Environment=d.LaunchEnvironment([]string{"HOME="+filepath.Join(p.Root,"home"),"PATH="+filepath.Dir(bin)+":/usr/local/bin:/usr/bin:/bin","TERM=xterm-256color","LANG=C.UTF-8"})
    return plan,nil
}
