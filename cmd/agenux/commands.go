package main

import (
    "errors"
    "fmt"
    "os"
    "path/filepath"
    "regexp"
)

const runtimeHelp = "Usage: agenux [--instance NAME] runtime COMMAND\nSee 'agenux runtime --help' for available commands."
const serviceHelp = "Usage: agenux [--instance NAME] service COMMAND\nSee 'agenux service --help' for available commands."

func commandArgs(args []string)([]string,error){
    if len(args)>0 && args[0]=="--instance" {
        if len(args)<3||!regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`).MatchString(args[1]){return nil,errors.New("usage: agenux --instance NAME COMMAND")}
        name:=args[1]
        if len(args)==5&&args[2]=="service"&&args[3]=="start"&&args[4]=="--all"{return nil,errors.New("choose --instance NAME or --all")}
        if err:=os.Setenv("AGENUX_INSTANCE",name);err!=nil{return nil,err}
        args=args[2:]
        if name!="default" && args[0]!="service" && args[0]!="mfa" && args[0]!="agent" && os.Getenv("AGENUX_HOME")=="" {
            home,err:=os.UserHomeDir();if err!=nil{return nil,err}
            if err=os.Setenv("AGENUX_HOME",filepath.Join(home,".local","share","agenux-instances",name,"state"));err!=nil{return nil,err}
        }
    }
    if len(args)==1 && (args[0]=="version" || args[0]=="--version" || args[0]=="-v"){
        date:=versionDate;if version=="dev"{date="development build"}
        fmt.Printf("agenux version %s (%s)\n%s\n",version,date,repositoryURL)
        return nil,nil
    }
    if handled,err:=commandHelp(args);handled{return nil,err}
    switch args[0] {
    case "service":
        if len(args)<2||args[1]=="uninstall"||args[1]=="install"||args[1]=="start"&&len(args)!=2&&!(len(args)==3&&args[2]=="--all"){return nil,errors.New(serviceHelp)}
    case "runtime":
        if len(args)>=2&&(args[1]=="status"||args[1]=="upgrade"||args[1]=="rollback"||args[1]=="auto"){return args,nil}
        if len(args)<2||args[1]!="install"{return nil,errors.New(runtimeHelp)}
    case "install","pi","mfa-enroll":
        return nil,errors.New("removed command; use runtime install, agent, or mfa enroll (see agenux --help)")
    }
    return args,nil
}
