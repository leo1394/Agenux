package main

import (
    "encoding/json"
    "errors"
    "io"
    "os"
    "os/exec"
    "path/filepath"
    "runtime"
)

func localPiEntry(home string)string{return filepath.Join(home,"runtime","pi","node_modules",".bin","pi")}

// Only inspect local prerequisites. An optional tool or a configuration file
// on disk says nothing about the health of a running service.
func localDoctor(args []string,out io.Writer)error{
    if len(args)!=0{return errors.New("usage: agenux doctor")}
    home:=os.Getenv("AGENUX_HOME")
    if home==""{
        dir,err:=os.UserHomeDir();if err!=nil{return err}
        home=filepath.Join(dir,".agenux")
    }
    if !filepath.IsAbs(home){return errors.New("AGENUX_HOME must be an absolute path")}
    resource,err:=poolPath(nil);if err!=nil{return err}
    exists:=func(path string)(bool,error){
        st,e:=os.Stat(path)
        if os.IsNotExist(e){return false,nil}
        if e!=nil{return false,e}
        if !st.Mode().IsRegular(){return false,errors.New("expected a regular file: "+path)}
        return true,nil
    }
    pi,err:=exists(localPiEntry(home));if err!=nil{return err}
    config,err:=exists(resource);if err!=nil{return err}
    _,bunErr:=exec.LookPath("bun")
    _,sshErr:=exec.LookPath("ssh")
    hints:=[]string{}
    if bunErr!=nil{hints=append(hints,"Install Bun to use local Pi.")}
    if !pi{hints=append(hints,"Run agenux runtime install to install local Pi.")}
    if !config{hints=append(hints,"For HTTPS, run agenux consumer init or specify an existing --config file.")}else{hints=append(hints,"Use agenux consumer status to check configured pools.")}
    return json.NewEncoder(out).Encode(map[string]any{
        "scope":"local","version":version,"platform":runtime.GOOS+"/"+runtime.GOARCH,
        "piEntryPresent":pi,"bunOnPath":bunErr==nil,"sshOnPath":sshErr==nil,
        "defaultConsumerConfigPresent":config,"hints":hints,
    })
}
