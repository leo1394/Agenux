package main

import (
    "bufio"
    "context"
    "crypto/hmac"
    "crypto/rand"
    "crypto/sha1"
    "crypto/subtle"
    "encoding/base32"
    "encoding/binary"
    "encoding/hex"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "os"
    "os/exec"
    "os/signal"
    "strconv"
    "strings"
    "syscall"
    "time"
)

type mfaAdminClient struct{command *exec.Cmd;in io.WriteCloser;replies *bufio.Reader}
func startMFAAdminClient(ctx context.Context,c nativeAgentContext)(*mfaAdminClient,error){
    uid,err:=strconv.ParseUint(c.account.Uid,10,32);if err!=nil||uid==0{return nil,errors.New("MFA requires a non-root state owner")}
    gid,err:=strconv.ParseUint(c.account.Gid,10,32);if err!=nil{return nil,err}
    if os.Geteuid()!=0&&uint32(os.Geteuid())!=uint32(uid){return nil,errors.New("Use the service account or sudo")}
    self,err:=os.Executable();if err!=nil{return nil,err}
    command:=exec.CommandContext(ctx,self,"mfa-state-worker",c.home);command.WaitDelay=time.Second
    command.Env=[]string{"HOME="+c.account.HomeDir,"PATH=/usr/bin:/bin"};command.Dir=c.account.HomeDir
    if os.Geteuid()==0{command.SysProcAttr=&syscall.SysProcAttr{Credential:&syscall.Credential{Uid:uint32(uid),Gid:uint32(gid),Groups:[]uint32{}}}}
    in,err:=command.StdinPipe();if err!=nil{return nil,err};out,err:=command.StdoutPipe();if err!=nil{in.Close();return nil,err}
    if err=command.Start();err!=nil{in.Close();out.Close();return nil,err}
    return &mfaAdminClient{command:command,in:in,replies:bufio.NewReaderSize(out,2048)},nil
}
func(c *mfaAdminClient)close(){c.in.Close();_=c.command.Wait()}
func(c *mfaAdminClient)call(request mfaStateRequest)(mfaStateReply,error){
    var reply mfaStateReply
    if json.NewEncoder(c.in).Encode(request)!=nil{return reply,errMFAAdmin}
    data,err:=c.replies.ReadSlice('\n');if err!=nil||json.Unmarshal(data,&reply)!=nil{return reply,errMFAAdmin}
    if !reply.OK{return reply,errMFAAdmin};return reply,nil
}
func enrollmentCounter(key []byte,code string,now time.Time)(int64,error){
    if len(key)!=20||len(code)!=6||now.Unix()<30{return 0,errors.New("Verification failed; existing key retained")}
    for _,ch:=range []byte(code){if ch<'0'||ch>'9'{return 0,errors.New("Verification failed; existing key retained")}}
    matched:=int64(-1)
    for _,counter:=range []int64{now.Unix()/30-1,now.Unix()/30,now.Unix()/30+1}{
        var message [8]byte;binary.BigEndian.PutUint64(message[:],uint64(counter));mac:=hmac.New(sha1.New,key);mac.Write(message[:]);digest:=mac.Sum(nil);offset:=digest[19]&15
        expected:=fmt.Sprintf("%06d",(binary.BigEndian.Uint32(digest[offset:offset+4])&0x7fffffff)%1000000)
        if subtle.ConstantTimeCompare([]byte(code),[]byte(expected))==1{matched=counter}
    }
    if matched<0{return 0,errors.New("Verification failed; existing key retained")};return matched,nil
}
func privateMFATerminal(in,out *os.File)error{
    if _,err:=privateTermios(in.Fd());err!=nil{return errors.New("MFA setup requires a private interactive terminal")}
    if _,err:=privateTermios(out.Fd());err!=nil{return errors.New("MFA setup requires a private interactive terminal")}
    a,err:=in.Stat();if err!=nil{return err};b,err:=out.Stat();if err!=nil{return err}
    if a.Sys().(*syscall.Stat_t).Rdev!=b.Sys().(*syscall.Stat_t).Rdev{return errors.New("MFA input and output must use the same terminal")};return nil
}
func readPrivateMFALine(ctx context.Context,reader *bufio.Reader)(string,error){
    type result struct{line string;err error};done:=make(chan result,1)
    go func(){line,err:=reader.ReadSlice('\n');done<-result{strings.TrimSpace(string(line)),err}}()
    select{case value:=<-done:return value.line,value.err;case <-ctx.Done():return "",ctx.Err()}
}
func prepareMFAKey(ctx context.Context,action string,in,out *os.File)([]byte,int64,bool,error){
    if err:=privateMFATerminal(in,out);err!=nil{return nil,0,false,err}
    reader:=bufio.NewReaderSize(in,128)
    if action=="rotate"{
        if _,err:=fmt.Fprint(out,"Replace the MFA key? Type ROTATE: ");err!=nil{return nil,0,false,err}
        answer,err:=readPrivateMFALine(ctx,reader);if err!=nil{return nil,0,false,err};if answer!="ROTATE"{return nil,0,true,nil}
    }
    key:=make([]byte,20);if _,err:=rand.Read(key);err!=nil{return nil,0,false,err}
    if _,err:=fmt.Fprintln(out,"Bind this TOTP setup key (SHA1, 6 digits, 30 seconds):\n"+base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(key));err!=nil{return nil,0,false,err}
    state,err:=privateTermios(in.Fd());if err!=nil{return nil,0,false,err};quiet:=state;quiet.Lflag &^= syscall.ECHO|syscall.ECHONL
    if err=setPrivateTermios(in.Fd(),&quiet);err!=nil{return nil,0,false,err}
    restored:=false;defer func(){if !restored{_=setPrivateTermios(in.Fd(),&state)}}()
    if _,err=fmt.Fprint(out,"Enter a code from the new authenticator: ");err!=nil{return nil,0,false,err}
    code,err:=readPrivateMFALine(ctx,reader);restoreErr:=setPrivateTermios(in.Fd(),&state);restored=restoreErr==nil;fmt.Fprintln(out)
    if err!=nil{return nil,0,false,err};if restoreErr!=nil{return nil,0,false,restoreErr}
    counter,err:=enrollmentCounter(key,code,time.Now());return key,counter,false,err
}
type mfaServiceControl struct{running func()(bool,error);stop,start func()error}
func commitMFAWithService(call func(mfaStateRequest)(mfaStateReply,error),service mfaServiceControl,key []byte,counter int64)error{
    running,err:=service.running();if err!=nil{return err}
    if running{if err=service.stop();err!=nil{return err}}
    reply,err:=call(mfaStateRequest{Operation:"commit",Key:hex.EncodeToString(key),Counter:counter})
    if err!=nil{
        if reply.Safe&&running{if service.start()!=nil{return errMFAAdmin}}
        return errMFAAdmin
    }
    if !running{return nil}
    if err=service.start();err==nil{return nil}
    // A failed start may still have a live child. Never restore underneath it.
    if service.stop()!=nil{return errMFAAdmin}
    if _,err=call(mfaStateRequest{Operation:"rollback"});err!=nil{return errMFAAdmin}
    if service.start()!=nil{return errMFAAdmin}
    return errors.New("Service restart failed; previous MFA key restored with a nondecreasing replay counter")
}
func mfaAdmin(action string)error{
    name:=os.Getenv("AGENUX_INSTANCE");if name==""{name="default"}
    reader:=hostManagementReader();c,err:=managementContext(reader,name);if err!=nil{return err}
    if c.production!=nil&&c.production.RuntimeOnly{return errors.New("MFA is unavailable on HTTPS-only instances")}
    return mfaForContext(action,name,reader,c,nil)
}
func mfaForContext(action,name string,reader managementReader,c nativeAgentContext,control *mfaServiceControl)error{
    if action=="rotate"&&c.config!=nil&&os.Geteuid()!=0{return errors.New("MFA rotation for a registered service requires sudo")}
    ctx,cancel:=signal.NotifyContext(context.Background(),syscall.SIGINT,syscall.SIGTERM,syscall.SIGHUP);defer cancel()
    client,err:=startMFAAdminClient(ctx,c);if err!=nil{return err};defer client.close()
    state,err:=client.call(mfaStateRequest{Operation:"inspect"});if err!=nil{return err}
    if action=="enroll"&&state.Registered{fmt.Println("MFA already registered");return nil}
    if action=="rotate"&&!state.Registered{return errors.New("Enroll MFA first")}
    service:=mfaServiceControl{running:func()(bool,error){return false,nil},stop:func()error{return nil},start:func()error{return nil}}
    if c.config!=nil{
        base,unit,label,e:=reader.paths(name);if e!=nil{return e};if e=trustedServiceFile(unit,0);e!=nil{return e}
        lifecycle:=serviceLifecycle{reader:reader,change:managementChange,wait:waitServiceState}
        service.running=func()(bool,error){return reader.running(label)}
        service.stop=func()error{if os.Geteuid()!=0{return errors.New("Stopping the service for MFA update requires sudo")};return lifecycle.stop(label)}
        service.start=func()error{return lifecycle.startRegistered(base,unit,label)}
        active,e:=service.running();if e!=nil{return e};if active&&os.Geteuid()!=0{return errors.New("Updating MFA for a running service requires sudo")}
    }
    if control!=nil{service=*control}
    key,counter,canceled,err:=prepareMFAKey(ctx,action,os.Stdin,os.Stdout);if err!=nil{return err};if canceled{fmt.Println("Canceled");return nil}
    if ctx.Err()!=nil{return ctx.Err()}
    if err=commitMFAWithService(client.call,service,key,counter);err!=nil{return err}
    if action=="enroll"{fmt.Println("MFA registered")}else{fmt.Println("MFA key rotated")};return nil
}
