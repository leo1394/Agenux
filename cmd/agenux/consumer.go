package main

import (
    security "agenux-cli/consumersecurity"
    consumerhttp "agenux-cli/internal/transport/https"
    "agenux-cli/internal/core"
    "agenux-cli/internal/execution"
)

// Keep the deployed JSON layout while passing each component only its inputs.
type consumerConfig struct{
    security.Service
    consumerhttp.Config
    StateDir string
    Runtime execution.TextRuntime
    MaxConcurrent int
    Limits core.Limits
}

func serveConsumer(path string)error{
    var c consumerConfig
    if err:=security.ReadConfig(path,&c);err!=nil{return err}
    broker,err:=execution.NewTextBroker(c.Audience,c.StateDir,c.Runtime,c.MaxConcurrent)
    if err!=nil{return err}
    service,err:=core.OpenTextService(c.Audience,c.StateDir,broker,c.Limits)
    if err!=nil{return err}
    defer service.Close()
    handler,err:=consumerhttp.Handler(c.Config,c.Origin,service)
    if err!=nil{return err}
    return c.Serve(handler)
}
