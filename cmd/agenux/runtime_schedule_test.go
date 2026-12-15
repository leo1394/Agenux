package main

import (
    "context"
    "testing"
    "os"
    "path/filepath"
    "time"
)

func TestAutomaticUpgradeAdmission(t *testing.T){
    var s runtimeSchedule
    defer s.stop()
    now:=time.Now()
    path:=t.TempDir()+"/config.json"
    c:=candidateDeployment{}
    s.tick(context.Background(),now,path,c)
    if !s.Next().IsZero()||s.Running(){t.Fatal("candidate scheduled")}
    c.Scope="production"
    s.tick(context.Background(),now,path,c)
    if s.Running()||!s.Next().Equal(now.Add(time.Minute)){t.Fatal("blocking startup")}
    s.tick(context.Background(),now.Add(time.Hour),path,c)
    if s.Running(){t.Fatal("unadmitted deployment scheduled")}
    marker:=filepath.Join(filepath.Dir(path),"admission.json")
    if err:=os.WriteFile(marker,[]byte("test"),0600);err!=nil{t.Fatal(err)}
    entered:=make(chan struct{})
    s.check=func(ctx context.Context,_ string,_ candidateDeployment)error{
        close(entered);<-ctx.Done();return nil
    }
    due:=now.Add(time.Hour)
    s.tick(context.Background(),due,path,c)
    select{case <-entered:case <-time.After(time.Second):t.Fatal("automatic check not started")}
    first:=s.Done()
    s.tick(context.Background(),due.Add(7*time.Hour),path,c)
    if s.Done()!=first||!s.Next().Equal(due.Add(6*time.Hour)){t.Fatal("overlapping checks")}
    if err:=os.Remove(marker);err!=nil{t.Fatal(err)}
    s.tick(context.Background(),due.Add(time.Minute),path,c)
    select{case <-first:case <-time.After(time.Second):t.Fatal("lost admission did not cancel check")}
    for _,value:=range []string{"on","off"}{
        args,err:=commandArgs([]string{"runtime","auto",value})
        if err!=nil||len(args)!=3||args[2]!=value{t.Fatal(err)}
    }
}
