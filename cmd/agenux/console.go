package main

import (
    "errors"
    "os"
    "os/exec"
    "path/filepath"
    "syscall"
)

func consoleArgs(args []string)([]string,error){
    usage:=errors.New("usage: agenux console init|start [--config FILE] (see agenux console --help)")
    if len(args)==0||args[0]!="init"&&args[0]!="start"||len(args)%2!=1{return nil,usage}
    seen:=map[string]bool{}
    for i:=1;i<len(args);i+=2{
        flag:=args[i]
        if seen[flag]||args[i+1]==""||args[i+1][0]=='-'{return nil,usage}
        seen[flag]=true
        if flag!="--config"&&(args[0]!="init"||flag!="--origin"&&flag!="--console-url"&&flag!="--redis-socket"){return nil,usage}
    }
    if args[0]=="init"{return args,nil}
    if len(args)==3{
        path,err:=filepath.Abs(args[2])
        return []string{path},err
    }
    home,err:=os.UserHomeDir();if err!=nil{return nil,err}
    return []string{filepath.Join(home,".config","agenux-console","issuer.json")},nil
}

func runConsole(args []string)error{
    command,err:=consoleArgs(args);if err!=nil{return err}
    binary,err:=exec.LookPath("agenux-console")
    if err!=nil{return errors.New("install the standalone agenux-console executable on PATH")}
    return syscall.Exec(binary,append([]string{binary},command...),os.Environ())
}
