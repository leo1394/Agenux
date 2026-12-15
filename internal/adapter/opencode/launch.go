package opencode

func BinaryPackage(os,arch string)(string,string,string){return "opencode-"+os+"-"+arch,"","package/bin/opencode"}
func Resume(id string)[]string{return []string{"--session",id}}

func ApplicationArgs(model string)[]string{
    // Suppress a separate title request containing the same user attachments.
    return []string{"run","--format","json","--model",model,"--title","Application"}
}

func Sandbox(model string)(string,[]string,[][2]string){
    args:=append([]string{"/opencode"},ApplicationArgs(model)...)
    return "/opencode",args,[][2]string{{"OPENCODE_CONFIG_CONTENT",`{"permission":{"*":"deny"},"plugin":[]}`},{"OPENCODE_DISABLE_AUTOUPDATE","true"}}
}
