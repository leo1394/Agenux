//go:build darwin || linux

// agenux-exec is a separate privileged execution broker, not the public core.
package main

import (
    "agenux-cli/internal/execution"
    "context"
    "flag"
    "fmt"
    "os"
    "os/signal"
    "syscall"
)
func run()error{
    if len(os.Args)==2&&os.Args[1]=="--history-import"{return execution.RunHistoryImportWorker(os.Stdin,os.Stdout)}
    if len(os.Args)==2&&os.Args[1]=="--native-extension"{return execution.RunExtensionWorker(os.Stdin,os.Stdout)}
    if len(os.Args)==4&&os.Args[1]=="--native-history"{return execution.RunHistoryWorker(os.Args[2],os.Args[3],os.Stdout)}
    instance:=flag.String("instance-id","","trusted system instance ID")
    policy:=flag.String("policy","","root-owned policy file")
    socket:=flag.String("socket","","private root-owned Unix socket path")
    flag.Parse();if flag.NArg()!=0||*policy==""||*socket==""{return execution.ErrIsolation}
    config,err:=execution.LoadInstancePolicy(*policy,*instance);if err!=nil{return execution.ErrIsolation}
    ctx,cancel:=signal.NotifyContext(context.Background(),syscall.SIGTERM,syscall.SIGINT);defer cancel()
    return execution.ListenBroker(ctx,*socket,config)
}
func main(){if err:=run();err!=nil{fmt.Fprintln(os.Stderr,"Execution broker unavailable");os.Exit(1)}}
