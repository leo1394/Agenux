package deployment

import (
    "bytes"
    "context"
    "errors"
    "path/filepath"
    "strings"
    "time"
)

func sshPath(path string)bool{
    return filepath.IsAbs(path)&&filepath.Clean(path)==path&&!strings.ContainsAny(path," \t\r\n\x00\"'\\#")
}
// SSHConfig replaces only the selected complete managed block. It never edits
// another instance, and refuses malformed markers or an unmanaged collision.
func SSHConfig(original []byte,instance,binary,socket string,enabled bool)([]byte,error){
    return sshConfig(original,instance,binary,socket,enabled,"service-stdio")
}
func CandidateSSHConfig(original []byte,instance,binary,socket string,enabled bool)([]byte,error){
    if !strings.HasPrefix(instance,"go-accept-"){return nil,errors.New("candidate SSH requires isolated instance")}
    return sshConfig(original,instance,binary,socket,enabled,"candidate-stdio")
}
func sshConfig(original []byte,instance,binary,socket string,enabled bool,entry string)([]byte,error){
    if len(original)>1048576||bytes.Contains(original,[]byte{0})||!instancePattern.MatchString(instance){return nil,errors.New("invalid SSH configuration")}
    suffix,subsystem:="","agenux"
    if instance=="discover"{suffix=" DISCOVERY";subsystem="agenux-discover"}else{suffix=" SUBSYSTEM";if instance!="default"{suffix+=" "+instance;subsystem+="-"+instance}}
    start,end:="# BEGIN AGENUX"+suffix,"# END AGENUX"+suffix
    lines:=strings.SplitAfter(string(original),"\n");var kept strings.Builder;inside,seen:=false,false
    for _,line:=range lines{
        marker:=strings.TrimSuffix(strings.TrimSuffix(line,"\n"),"\r")
        if marker==start{if inside||seen{return nil,errors.New("invalid managed SSH block")};inside=true;seen=true;continue}
        if marker==end{if !inside{return nil,errors.New("invalid managed SSH block")};inside=false;continue}
        if inside{if strings.HasPrefix(marker,"# BEGIN AGENUX")||strings.HasPrefix(marker,"# END AGENUX"){return nil,errors.New("nested managed SSH block")};continue}
        fields:=strings.Fields(line)
        if enabled&&len(fields)>1&&strings.EqualFold(fields[0],"Subsystem")&&fields[1]==subsystem{return nil,errors.New("unmanaged SSH subsystem collision")}
        kept.WriteString(line)
    }
    if inside{return nil,errors.New("unterminated managed SSH block")}
    if !enabled{return []byte(kept.String()),nil}
    if !sshPath(binary)||(instance!="discover"&&!sshPath(socket)){return nil,errors.New("unsafe SSH command path")}
    command:=binary+" "+entry+" --socket "+socket;if instance=="discover"{command=binary+" discover"}
    return []byte(start+"\nSubsystem "+subsystem+" "+command+"\n"+end+"\n"+kept.String()),nil
}

// CompareReplace must durably compare and replace under an installer-owned lock,
// preserve file metadata, and return an error on any uncertain commit. A failed
// reload may have applied the candidate, so restoration also requires reload.
type SSHTransaction struct {
    Read func()([]byte,error)
    Validate func(context.Context,[]byte)error
    CompareReplace func(expected,replacement []byte)error
    Reload func(context.Context)error
}
func(t SSHTransaction)Apply(ctx context.Context,candidate func([]byte)([]byte,error))error{
    if t.Read==nil||t.Validate==nil||t.CompareReplace==nil||t.Reload==nil||candidate==nil{return errors.New("invalid SSH transaction")}
    old,err:=t.Read();if err!=nil{return err};old=bytes.Clone(old)
    next,err:=candidate(bytes.Clone(old));if err!=nil{return err}
    if err=t.Validate(ctx,next);err!=nil{return err};if ctx.Err()!=nil{return ctx.Err()}
    if bytes.Equal(old,next){return nil}
    if err=t.CompareReplace(old,next);err!=nil{
        // An atomic rename can commit before directory Sync fails. Inspect only,
        // and restore solely if the exact candidate is still installed.
        actual,readErr:=t.Read();if readErr!=nil{return errors.Join(err,readErr)}
        if bytes.Equal(actual,next){return errors.Join(err,t.restore(next,old))};return err
    }
    if err=t.Reload(ctx);err!=nil{return errors.Join(err,t.restore(next,old))};return nil
}
func(t SSHTransaction)restore(next,old []byte)error{
    // A canceled installation still needs a bounded rollback opportunity.
    ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
    if err:=t.Validate(ctx,old);err!=nil{return err}
    if err:=t.CompareReplace(next,old);err!=nil{return err}
    return t.Reload(ctx)
}
