package core

import (
    "agenux-cli/internal/adapter"
    "context"
    "strings"
    "testing"
)
func TestExecutionProfilesPinDistinctPrincipalHomes(t *testing.T){
    s,first:=fixture(t);second:=first;second.ID="00000000-0000-4000-8000-000000000099"
    profile:=func(home string)adapter.Profile{return adapter.Profile{Type:"pi",Executable:"/opt/agenux/bun",PiEntry:"/opt/agenux/pi.js",Bridge:"/opt/agenux/bridge.ts",DataRoot:"/var/agenux/data",Environment:[]string{"HOME="+home}}}
    configured:=map[string]ExecutionProfile{first.ID:{UID:70001,Native:profile("/var/agenux/p1")},second.ID:{UID:70002,Native:profile("/var/agenux/p2")}}
    bound,err:=s.buildExecutionProfiles(configured,"/var/agenux/broker.sock");if err!=nil{t.Fatal(err)}
    a,err:=s.sessions.Open(first);if err!=nil{t.Fatal(err)};b,err:=s.sessions.Open(second);if err!=nil{t.Fatal(err)}
    ap,err:=bound[first.ID].Native.Plan(context.Background(),first,a);if err!=nil{t.Fatal(err)};bp,err:=bound[second.ID].Native.Plan(context.Background(),second,b);if err!=nil{t.Fatal(err)}
    if ap.Environment[0]!="HOME=/var/agenux/p1"||bp.Environment[0]!="HOME=/var/agenux/p2"||!strings.Contains(ap.Directory,first.ID)||!strings.Contains(bp.Directory,second.ID){t.Fatal("execution identity mixed")}
    configured[first.ID].Native.Environment[0]="HOME=/changed";again,err:=bound[first.ID].Native.Plan(context.Background(),first,a);if err!=nil||again.Environment[0]!=ap.Environment[0]{t.Fatal("profile not immutable",err)}
    configured[first.ID]=ExecutionProfile{UID:70002,Native:profile("/var/agenux/p1")};if _,err=s.buildExecutionProfiles(configured,"/var/agenux/broker.sock");err!=ErrConfig{t.Fatal("shared UID accepted")}
    configured[first.ID]=ExecutionProfile{UID:70001,Native:profile("/var/agenux/p2")};if _,err=s.buildExecutionProfiles(configured,"/var/agenux/broker.sock");err!=ErrConfig{t.Fatal("shared HOME accepted")}
}

func TestOpenCodeExecutionProfilesWireCommonOperations(t *testing.T){
    s,owner:=fixture(t);s.config.AgentType="opencode"
    profiles:=map[string]ExecutionProfile{owner.ID:{UID:70001,Native:adapter.Profile{Type:"opencode",Executable:"/opt/opencode",DataRoot:"/var/agenux/data",Environment:[]string{"HOME=/var/agenux/home"}}}}
    if err:=s.wireExecutionProfiles(profiles,"/var/agenux/broker.sock","");err!=nil{t.Fatal(err)}
    methods:=map[string]bool{};for _,method:=range s.advertisedMethods(){methods[method]=true};for _,method:=range []string{"task.send","task.cancel","session.history","composer.catalog"}{if !methods[method]{t.Fatal("production wiring absent",method)}}
    sid,err:=s.sessions.Open(owner);if err!=nil{t.Fatal(err)};page,err:=s.nativeHistory(context.Background(),owner,sid,nil);if err!=nil||page.Messages==nil||len(page.Messages)!=0{t.Fatal("empty history should not contact broker or create native",err)}
    cursor:=1;if _,err=s.nativeHistory(context.Background(),owner,sid,&cursor);err!=adapter.ErrHistory{t.Fatal("invalid empty cursor",err)}
    if _,err=s.extension(context.Background(),owner,"skill.install",nil);err!=adapter.ErrParameters{t.Fatal("invalid install accepted",err)}
}
