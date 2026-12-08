package main

import (
    "agenux-cli/internal/execution"
    "agenux-cli/internal/task"
    "bytes"
    "encoding/json"
    "errors"
    "io"
    "os"
    "path/filepath"
    "strings"
)

// Fixed administrator argv selects the native executable. A task request can
// supply report text, never an executable, environment or permission policy.
func acpTaskPrompt(input io.Reader)([]byte,error){
    var request execution.FixedTaskRequest
    decoder:=json.NewDecoder(io.LimitReader(input,524289));decoder.DisallowUnknownFields()
    if decoder.Decode(&request)!=nil||decoder.Decode(new(any))!=io.EOF||strings.TrimSpace(request.Text)==""||len(request.Text)>262144||len(request.Attachments)!=0{return nil,errors.New("invalid ACP report input")}
    text:="Prepare a text report for this request.\n"+request.Text
    if request.Dispatch!=nil{raw,err:=json.Marshal(request.Dispatch);if err!=nil{return nil,err};if _,err=task.ParseDispatch(raw);err!=nil{return nil,err};text="Dispatch context (time estimate is advisory): "+string(raw)+"\n\n"+text}
    return []byte(text),nil
}
func acpTask(args []string,input io.Reader,out io.Writer)error{
    if os.Geteuid()==0||len(args)!=2||args[0]!="--executable"||!filepath.IsAbs(args[1])||filepath.Clean(args[1])!=args[1]{return errors.New("ACP report requires isolated execution identity and fixed executable")}
    prompt,err:=acpTaskPrompt(input);if err!=nil{return err};cwd,err:=os.Getwd();if err!=nil{return err}
    var output bytes.Buffer
    if err=executeACP(manifest{Type:"opencode",Executable:args[1],Args:[]string{"acp"}},cwd,prompt,&output,true);err!=nil{return err}
    var response struct{Text string `json:"text"`;Usage json.RawMessage `json:"usage"`}
    if json.Unmarshal(output.Bytes(),&response)!=nil||response.Text==""{return errors.New("invalid ACP report result")}
    return json.NewEncoder(out).Encode(map[string]any{"parts":[]map[string]string{{"text":response.Text}},"usage":response.Usage})
}
