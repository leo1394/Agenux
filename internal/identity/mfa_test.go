package identity

import (
    "agenux-cli/internal/store"
    "crypto/hmac"
    "crypto/sha1"
    "encoding/binary"
    "fmt"
    "os"
    "path/filepath"
    "sync"
    "sync/atomic"
    "testing"
    "time"
)

const syntheticKey="12345678901234567890"
func mfaFixture(t *testing.T)(*MFA,*store.Store,string){
    t.Helper();home:=t.TempDir();os.Chmod(home,0700)
    if err:=os.WriteFile(filepath.Join(home,"mfa.key"),[]byte(syntheticKey),0600);err!=nil{t.Fatal(err)}
    s,err:=store.OpenCandidate(home);if err!=nil{t.Fatal(err)};t.Cleanup(func(){s.Close()})
    m,err:=LoadMFA(s);if err!=nil{t.Fatal(err)};return m,s,home
}
func syntheticCode(now time.Time)string{
    var data [8]byte;binary.BigEndian.PutUint64(data[:],uint64(now.Unix()/30))
    mac:=hmac.New(sha1.New,[]byte(syntheticKey));mac.Write(data[:]);digest:=mac.Sum(nil);offset:=digest[19]&15
    return fmt.Sprintf("%06d",(binary.BigEndian.Uint32(digest[offset:offset+4])&0x7fffffff)%1000000)
}
func TestMFAVectorReplayAndRestart(t *testing.T){
    m,s,home:=mfaFixture(t);now:=time.Unix(59,0)
    ok,err:=m.Verify("287082",now);if !ok||err!=nil{t.Fatal(ok,err)}
    st,_:=os.Stat(filepath.Join(home,"mfa.key"));if st.Mode().Perm()!=0400{t.Fatal("legacy key not sealed")}
    data,_:=os.ReadFile(filepath.Join(home,"mfa.counter"));if string(data)!="1"{t.Fatal("incompatible counter")}
    s.Close();s,err=store.OpenCandidate(home);if err!=nil{t.Fatal(err)};defer s.Close()
    m,err=LoadMFA(s);if err!=nil{t.Fatal(err)}
    if ok,err=m.Verify("287082",now);ok||err!=nil{t.Fatal("replay accepted",err)}
}
func TestMFAConcurrentCodeAcceptedOnce(t *testing.T){
    m,_,_:=mfaFixture(t);var accepted atomic.Int32;var group sync.WaitGroup
    for i:=0;i<16;i++{group.Add(1);go func(){defer group.Done();ok,err:=m.Verify("287082",time.Unix(59,0));if err!=nil{t.Error(err)};if ok{accepted.Add(1)}}()}
    group.Wait();if accepted.Load()!=1{t.Fatal("duplicate acceptance",accepted.Load())}
}
func TestMFAFailureLimitAndRecovery(t *testing.T){
    m,_,_:=mfaFixture(t);now:=time.Unix(1111111109,0)
    for i:=0;i<5;i++{if ok,err:=m.Verify("invalid",now);ok||err!=nil{t.Fatal(ok,err)}}
    if ok,err:=m.Verify("081804",now);ok||err!=nil{t.Fatal("rate limit bypass",err)}
    later:=now.Add(time.Minute)
    if ok,err:=m.Verify(syntheticCode(later),later);!ok||err!=nil{t.Fatal(ok,err)}
}
func TestMFAUnsafeKeyAndCounter(t *testing.T){
    for _,kind:=range []string{"symlink-key","hardlink-key","public-key","short-key","symlink-counter","public-counter","corrupt-counter"}{
        t.Run(kind,func(t *testing.T){
            _,s,home:=mfaFixture(t);key:=filepath.Join(home,"mfa.key");counter:=filepath.Join(home,"mfa.counter")
            switch kind{
            case "symlink-key":os.Rename(key,key+".real");os.Symlink(key+".real",key)
            case "hardlink-key":os.Link(key,key+".alias")
            case "public-key":os.Chmod(key,0644)
            case "short-key":os.Chmod(key,0600);os.WriteFile(key,[]byte("short"),0600)
            case "symlink-counter":os.Symlink(key,counter)
            case "public-counter":
                if err:=os.WriteFile(counter,[]byte("1"),0644);err!=nil{t.Fatal(err)}
                if err:=os.Chmod(counter,0644);err!=nil{t.Fatal(err)}
            case "corrupt-counter":os.WriteFile(counter,[]byte("NaN"),0600)
            }
            if _,err:=LoadMFA(s);err==nil{t.Fatal("unsafe state accepted")}
        })
    }
}
func TestMFAWriteFailureDoesNotAuthenticate(t *testing.T){
    m,s,_:=mfaFixture(t);s.Close()
    if ok,err:=m.Verify("287082",time.Unix(59,0));ok||err==nil{t.Fatal("authenticated without durable state")}
    if ok,err:=m.Verify("287082",time.Unix(59,0));ok||err!=ErrMFAState{t.Fatal("failed verifier reused")}
}

func TestMFACounterRollbackFailsClosed(t *testing.T){
    m,_,home:=mfaFixture(t)
    if ok,err:=m.Verify("287082",time.Unix(59,0));!ok||err!=nil{t.Fatal(ok,err)}
    if err:=os.Remove(filepath.Join(home,"mfa.counter"));err!=nil{t.Fatal(err)}
    if ok,err:=m.Verify("287082",time.Unix(59,0));ok||err!=ErrMFAState{t.Fatal("counter rollback accepted",err)}
}
