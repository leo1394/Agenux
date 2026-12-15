package execution

import (
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/task"
    "os"
)

// Export only a reviewed task contract, never executable paths or arguments.
// The ledger's profile catalog is instance-wide, so each execution principal
// must implement every enabled name. Missing policies must fail at startup.
func (p *IsolatedPolicy) DeploymentTasks(requested []task.Profile)([]task.Profile,error){
    if os.Geteuid()!=0||p==nil{return nil,ErrIsolation}
    return deploymentTasks(p.profiles,requested)
}
func deploymentTasks(profiles map[string]IsolatedProfile,requested []task.Profile)([]task.Profile,error){
    if len(requested)>64{return nil,ErrIsolation}
    result:=[]task.Profile{};names:=map[string]bool{}
    for _,contract:=range requested{
        if !fixedTaskName.MatchString(contract.Name)||names[contract.Name]||len(profiles)==0{return nil,ErrIsolation};names[contract.Name]=true
        media:=map[string]bool{};for _,kind:=range contract.InputMedia{if !attachment.TaskMedia(kind)||media[kind]{return nil,ErrIsolation};media[kind]=true}
        for _,profile:=range profiles{
            var selected *FixedTaskProfile
            for i:=range profile.Tasks{if profile.Tasks[i].Name==contract.Name{if selected!=nil{return nil,ErrIsolation};selected=&profile.Tasks[i]}}
            if selected==nil||!validFixedProfile(*selected){return nil,ErrIsolation}
            if contract.Native!=(selected.Protocol=="native"){return nil,ErrIsolation}
            if contract.Native&&(profile.TaskExecutor==nil||len(media)!=0||contract.RequireInput){return nil,ErrIsolation}
            // Text-only fixtures do not receive stdin. Pi PDFs require the
            // separately pinned converter; JSON executors receive typed parts.
            if selected.Protocol=="text"&&len(media)>0{return nil,ErrIsolation}
            if selected.Protocol=="pi-rpc"{
                if !validPiTaskProfile(*selected,profile.Native)||media["application/pdf"]&&selected.PDFExecutable==""{return nil,ErrIsolation}
            }
        }
        copy:=contract;copy.InputMedia=append([]string(nil),contract.InputMedia...);result=append(result,copy)
    };return result,nil
}
