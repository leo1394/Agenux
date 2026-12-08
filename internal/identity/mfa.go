package identity

import (
    "agenux-cli/internal/store"
    "crypto/hmac"
    "crypto/sha1"
    "crypto/subtle"
    "encoding/binary"
    "errors"
    "fmt"
    "os"
    "strconv"
    "strings"
    "sync"
    "time"
)

var ErrMFAState = errors.New("invalid MFA state")

// MFA is instance-scoped and shared by all connections. Load it once after
// acquiring the candidate store. It never logs codes or key material.
// The 20-byte key and decimal counter are compatible with the JS verifier.
// Only isolated candidate state is supported until coordinated migration exists.
type MFA struct {
    state *store.Store
    key []byte
    mu sync.Mutex
    failures []time.Time
    failed bool
    last int64
}

func LoadMFA(state *store.Store)(*MFA,error){
    if state==nil{return nil,ErrMFAState}
    m:=&MFA{state:state}
    err:=state.Update(func(tx *store.Tx)error{
        key,err:=tx.Read("mfa.key",20,0400)
        if err!=nil||len(key)!=20{return ErrMFAState}
        if m.last,err=readCounter(tx);err!=nil{return err}
        m.key=key;return nil
    })
    if err!=nil{return nil,err};return m,nil
}
func readCounter(tx *store.Tx)(int64,error){
    data,err:=tx.Read("mfa.counter",32,0600)
    if os.IsNotExist(err){return -1,nil};if err!=nil{return 0,ErrMFAState}
    text:=strings.TrimSpace(string(data))
    n,err:=strconv.ParseInt(text,10,64)
    if err!=nil||n< -1||n>9007199254740991{return 0,ErrMFAState}
    return n,nil
}

func (m *MFA) Verify(code string,now time.Time)(bool,error){
    m.mu.Lock();defer m.mu.Unlock()
    if m.failed{return false,ErrMFAState}
    failures:=m.failures[:0]
    for _,at:=range m.failures{if at.After(now.Add(-time.Minute)){failures=append(failures,at)}}
    m.failures=failures
    if len(failures)>=5{return false,nil}
    valid:=len(code)==6
    for _,b:=range []byte(code){if b<'0'||b>'9'{valid=false}}
    accepted:=false
    err:=m.state.Update(func(tx *store.Tx)error{
        last,err:=readCounter(tx);if err!=nil{return err}
        if last<m.last{return ErrMFAState}
        step:=now.Unix()/30
        if valid&&now.Unix()>=0{
            for _,counter:=range []int64{step-1,step,step+1}{
                if counter<0||counter<=last{continue}
                var data [8]byte;binary.BigEndian.PutUint64(data[:],uint64(counter))
                mac:=hmac.New(sha1.New,m.key);mac.Write(data[:]);digest:=mac.Sum(nil)
                offset:=int(digest[len(digest)-1]&15)
                number:=(binary.BigEndian.Uint32(digest[offset:offset+4])&0x7fffffff)%1000000
                expected:=fmt.Sprintf("%06d",number)
                if subtle.ConstantTimeCompare([]byte(code),[]byte(expected))!=1{continue}
                if err=tx.Write("mfa.counter",[]byte(strconv.FormatInt(counter,10)));err!=nil{return err}
                m.last=counter;accepted=true;return nil
            }
        }
        return nil
    })
    if err!=nil{m.failed=true;return false,ErrMFAState}
    if accepted{m.failures=nil}else{m.failures=append(m.failures,now)}
    return accepted,nil
}
