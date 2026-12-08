package main

import (
    "os"
    "path/filepath"
    "testing"
)

func TestManifestPolicy(t *testing.T){
    file:=filepath.Join(t.TempDir(),"agent.yaml")
    for _,c:=range []struct{body string;valid bool}{
        {"type: demo\nexecutable: example\nsandbox: local\nargs: [acp]\n",true},
        {"type: demo\nexecutable: example\nsandbox: docker\nimage: example:latest\n",false},
        {"type: demo\nexecutable: example\nsandbox: local\nunknown: true\n",false},
        {"type: pi\nexecutable: example\nsandbox: local\n",false},
    }{
        if err:=os.WriteFile(file,[]byte(c.body),0600);err!=nil{t.Fatal(err)}
        _,err:=load(file)
        if (err==nil)!=c.valid{t.Fatalf("manifest accepted=%t, want %t",err==nil,c.valid)}
    }
}
