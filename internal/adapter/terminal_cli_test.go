package adapter

import (
    "context"
    "reflect"
    "testing"
)

func TestTerminalAdapters(t *testing.T){
    for kind,command:=range map[string]string{"claude-code":"claude","deepseek-harness":"dsh","antigravity":"agy","grok-build":"grok","kimi-code":"kimi","codebuddy":"codebuddy","zcode":"zcode"}{
        t.Run(kind,func(t *testing.T){
            d:=Lookup(kind)
            if d.CLI.Command!=command||!d.System()||!d.ExecutableRuntime()||!d.TerminalOnly()||d.Text!=TextHeadless||d.CreatesSession()||!d.Tasks||d.Imports||d.ClientTools||d.Skills||d.External{t.Fatal("incorrect capabilities")}
            state,repo,owner,a:=fixture(t)
            b,err:=repo.Open(owner);if err!=nil{t.Fatal(err)}
            p:=Profile{Type:kind,Executable:"/opt/"+command,DataRoot:"/data",Environment:[]string{"HOME=/home/test"}}
            native,err:=New(state,repo,p,nil);if err!=nil{t.Fatal(err)}
            var args []string
            if kind=="deepseek-harness"{args=[]string{"tui"}}
            for _,id:=range []string{a,b,a}{
                plan,err:=native.Plan(context.Background(),owner,id)
                if err!=nil||plan.NativeID!=id||plan.Executable!=p.Executable||!reflect.DeepEqual(plan.Args,args){t.Fatal("terminal plan",err,plan.Args)}
            }
            if _,err=d.Arguments(p,owner.ID,a,b);err==nil{t.Fatal("mixed sessions")}
            if _,err=d.TextArgs("m","");err!=nil{t.Fatal("missing HTTPS profile")}
        })
    }
}
