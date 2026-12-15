// Package storage owns the private attachment directory. Its caller holds the
// service's exclusive state lock and serializes mutations with session claims.
package storage

import (
    "agenux-cli/internal/attachment"
    "agenux-cli/internal/store"
    "bufio"
    "crypto/rand"
    "encoding/base64"
    "encoding/json"
    "io"
    "os"
    "path/filepath"
    "regexp"
    "slices"
    "strings"
    "time"
)

type Scope struct{Owner,Session string}
type record struct{
    Scope
    attachment.Metadata
    KeyHash string
}
type Store struct{
    dir string
    rows map[string]record
}
var idPattern=regexp.MustCompile("^[A-Za-z0-9_-]{32}$")

func Open(root string)(*Store,error){
    s:=&Store{filepath.Join(root,".attachments"),map[string]record{}}
    if err:=os.Mkdir(s.dir,0700);err!=nil&&!os.IsExist(err){return nil,err}
    st,err:=os.Lstat(s.dir)
    if err!=nil||!st.IsDir()||st.Mode().Perm()!=0700{return nil,attachment.ErrInvalid}
    files,err:=os.ReadDir(s.dir);if err!=nil{return nil,err}
    for _,file:=range files{
        id:=file.Name()
        if strings.HasPrefix(id,".pending-")&&file.Type().IsRegular(){
            if err=os.Remove(filepath.Join(s.dir,id));err!=nil{return nil,err}
            continue
        }
        if !idPattern.MatchString(id)||len(s.rows)>=2048{return nil,attachment.ErrInvalid}
        r,_,err:=s.read(id,false);if err!=nil{return nil,err}
        s.rows[id]=r
    }
    return s,s.Sweep(time.Now().Unix())
}

func(s *Store)read(id string,body bool)(record,[]byte,error){
    var r record
    path:=filepath.Join(s.dir,id)
    info,err:=os.Lstat(path)
    if err!=nil||!info.Mode().IsRegular()||info.Mode().Perm()!=0600||info.Size()>attachment.MaxBytes+2048{return r,nil,attachment.ErrInvalid}
    f,err:=os.Open(path);if err!=nil{return r,nil,err};defer f.Close()
    st,err:=f.Stat();if err!=nil||!os.SameFile(st,info){return r,nil,attachment.ErrInvalid}
    b:=bufio.NewReaderSize(f,2048)
    line,err:=b.ReadSlice('\n')
    if err!=nil||json.Unmarshal(line,&r)!=nil||r.ID!=id||r.Size<=0||r.Size>attachment.MaxBytes||int64(len(line)+r.Size)!=info.Size(){return r,nil,attachment.ErrInvalid}
    if !body{return r,nil,nil}
    data:=make([]byte,r.Size)
    if _,err=io.ReadFull(b,data);err!=nil||attachment.Digest(data)!=r.SHA256{return r,nil,attachment.ErrInvalid}
    return r,data,nil
}

func(s *Store)Sweep(now int64)error{
    for id,r:=range s.rows{
        if r.Expires<=now{
            if err:=s.Delete(r.Scope,id);err!=nil{return err}
        }
    }
    return nil
}

func(s *Store)Put(scope Scope,key,kind,sum string,data []byte)(attachment.Metadata,error){
    var empty attachment.Metadata
    if !idPattern.MatchString(scope.Session)||scope.Owner==""||key==""||len(data)==0||len(data)>attachment.MaxBytes||attachment.Digest(data)!=sum{return empty,attachment.ErrInvalid}
    now:=time.Now().Unix()
    if err:=s.Sweep(now);err!=nil{return empty,err}
    hash:=attachment.Digest([]byte(key))
    total,owner,session,count:=len(data),len(data),len(data),0
    for _,r:=range s.rows{
        total+=r.Size
        if r.Owner==scope.Owner{owner+=r.Size}
        if r.Scope!=scope{continue}
        session+=r.Size;count++
        if r.KeyHash==hash{
            if r.SHA256!=sum||r.MediaType!=kind{return empty,attachment.ErrConflict}
            return r.Metadata,nil
        }
    }
    if total>512<<20||owner>32<<20||session>16<<20||count>=32||len(s.rows)>=2048{return empty,attachment.ErrLimit}
    var nonce [24]byte
    if _,err:=rand.Read(nonce[:]);err!=nil{return empty,err}
    id:=base64.RawURLEncoding.EncodeToString(nonce[:])
    r:=record{scope,attachment.Metadata{ID:id,MediaType:kind,Size:len(data),SHA256:sum,Expires:now+attachment.Lifetime},hash}
    f,err:=os.CreateTemp(s.dir,".pending-");if err!=nil{return empty,err}
    defer os.Remove(f.Name())
    err=json.NewEncoder(f).Encode(r)
    if err==nil{_,err=f.Write(data)}
    if err==nil{err=f.Sync()}
    if closeErr:=f.Close();err==nil{err=closeErr}
    if err!=nil{return empty,err}
    if err=os.Link(f.Name(),filepath.Join(s.dir,id));err!=nil{return empty,err}
    s.rows[id]=r
    return r.Metadata,s.sync()
}

func(s *Store)sync()error{
    return store.SyncDir(s.dir)
}

func(s *Store)List(scope Scope)[]attachment.Metadata{
    out:=[]attachment.Metadata{}
    now:=time.Now().Unix()
    for _,r:=range s.rows{if r.Scope==scope&&r.Expires>now{out=append(out,r.Metadata)}}
    slices.SortFunc(out,func(a,b attachment.Metadata)int{return strings.Compare(a.ID,b.ID)})
    return out
}

func(s *Store)Get(scope Scope,id string)(attachment.File,error){
    var empty attachment.File
    saved,ok:=s.rows[id]
    if !ok||saved.Scope!=scope||saved.Expires<=time.Now().Unix(){return empty,attachment.ErrMissing}
    r,data,err:=s.read(id,true)
    if err!=nil||r!=saved{return empty,attachment.ErrInvalid}
    return attachment.File{Metadata:r.Metadata,Data:data},nil
}

func(s *Store)Delete(scope Scope,id string)error{
    r,ok:=s.rows[id]
    if !ok||r.Scope!=scope{return attachment.ErrMissing}
    if err:=os.Remove(filepath.Join(s.dir,id));err!=nil{return err}
    delete(s.rows,id)
    return s.sync()
}
