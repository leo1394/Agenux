package execution

import (
    "agenux-cli/internal/task"
    "testing"
)
func TestDeploymentTaskContractsRequireEveryExecutionIdentity(t *testing.T){
    fixed,_:=fixedFixture(t,"json");first:=isolationFixture().Profiles[0];first.Tasks=[]FixedTaskProfile{fixed}
    second:=first;second.Principal="00000000-0000-4000-8000-000000000099"
    profiles:=map[string]IsolatedProfile{first.Principal:first,second.Principal:second}
    requested:=[]task.Profile{{Name:"report",RequireInput:true,InputMedia:[]string{"image/png","application/pdf"}}}
    result,e:=deploymentTasks(profiles,requested);if e!=nil||len(result)!=1||!result[0].RequireInput{t.Fatal(result,e)}
    result[0].InputMedia[0]="changed";if requested[0].InputMedia[0]!="image/png"{t.Fatal("mutable authority")}
    second.Tasks=nil;profiles[second.Principal]=second
    if _,e=deploymentTasks(profiles,requested);e!=ErrIsolation{t.Fatal("missing executor accepted",e)}
    second.Tasks=[]FixedTaskProfile{fixed};second.Tasks[0].Protocol="text";profiles[second.Principal]=second
    if _,e=deploymentTasks(profiles,requested);e!=ErrIsolation{t.Fatal("unsupported input silently discarded",e)}
    if _,e=deploymentTasks(profiles,[]task.Profile{{Name:"report"}});e!=nil{t.Fatal(e)}
    for _,bad:=range [][]task.Profile{{{Name:"unknown"}},{{Name:"report"},{Name:"report"}},{{Name:"report",InputMedia:[]string{"text/html"}}}}{if _,e=deploymentTasks(profiles,bad);e!=ErrIsolation{t.Fatal("invalid contract accepted",e)}}
}
