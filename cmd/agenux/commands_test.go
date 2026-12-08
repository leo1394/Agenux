package main

import (
    "reflect"
    "testing"
)

func TestCommandNormalization(t *testing.T){
    for _,row:=range []struct{in,out []string}{
        {[]string{"runtime","install","-r","custom.txt"},[]string{"runtime","install","-r","custom.txt"}},
        {[]string{"agent"},[]string{"agent"}},
        {[]string{"service","stop"},[]string{"service","stop"}},
    }{got,err:=commandArgs(row.in);if err!=nil||!reflect.DeepEqual(got,row.out){t.Fatalf("%v: %v %v",row.in,got,err)}}
}

func TestCommandInvalidInstance(t *testing.T){
    for _,name:=range []string{"install","pi","mfa-enroll"}{if _,err:=commandArgs([]string{name});err==nil{t.Fatal("accepted removed command",name)}}
    if _,err:=commandArgs([]string{"--instance","../default","service","stop"});err==nil{t.Fatal("accepted traversal")}
    if _,err:=commandArgs([]string{"runtime","remove"});err==nil{t.Fatal("accepted unknown action")}
}

func TestCommandNamedManagementPreservesHome(t *testing.T){
    t.Setenv("AGENUX_HOME","");t.Setenv("AGENUX_INSTANCE","")
    got,err:=commandArgs([]string{"--instance","test","service","status"})
    if err!=nil||!reflect.DeepEqual(got,[]string{"service","status"}){t.Fatal(got,err)}
}
