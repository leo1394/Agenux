// Privileged cold-cutover entry. Not reachable through the public A2X service.
package main

import (
    "agenux-cli/internal/deployment"
    "context"
    "errors"
    "fmt"
    "os"
    "os/signal"
    "syscall"
)
func run(args []string)error{
    if len(args)!=3||args[1]!="--plan"||(args[0]!="preflight"&&args[0]!="apply"&&args[0]!="recover"&&args[0]!="rollback"){return errors.New("usage: agenux-install preflight|apply|recover|rollback --plan ROOT_OWNED_JSON")}
    ctx,cancel:=signal.NotifyContext(context.Background(),syscall.SIGINT,syscall.SIGTERM);defer cancel()
    return deployment.RunProductionInstall(ctx,args,os.Stdout)
}
func main(){if err:=run(os.Args[1:]);err!=nil{fmt.Fprintln(os.Stderr,"Installation refused:",err);os.Exit(1)}}
