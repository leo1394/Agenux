package codex

func Resume(id string)[]string{
    return []string{"--no-daemon","--sandbox","workspace-write","--ask-for-approval","on-request","resume",id}
}

func ApplicationArgs(model,url string)[]string{
    provider:="model_providers.guard={ name=\"Guard\", base_url=\""+url+"\", wire_api=\"responses\", requires_openai_auth=true, supports_websockets=false, request_max_retries=0, stream_max_retries=0 }"
    return []string{"--no-daemon","--ask-for-approval","never","--disable","shell_tool","--disable","unified_exec",
        "--disable","hooks","--disable","plugins","-c","web_search=\"disabled\"","-c","model_provider=\"guard\"","-c",provider,"-c","approval_policy=\"never\"",
        "exec","--ephemeral","--skip-git-repo-check","--sandbox","read-only","--json","--model",model,"-"}
}

func BinaryPackage(os,arch string)(string,string,string){
    cpu:=map[string]string{"x64":"x86_64","arm64":"aarch64"}[arch]
    platform:=map[string]string{"darwin":"apple-darwin","linux":"unknown-linux-musl"}[os]
    if cpu==""||platform==""{return "","",""}
    return "@openai/codex","-"+os+"-"+arch,"package/vendor/"+cpu+"-"+platform+"/bin/codex"
}
