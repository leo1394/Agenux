package deployment

import (
    "bytes"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "errors"
    "io"
    "os"
    "path/filepath"
    "syscall"
)
type artifactJournal struct{Version int;Target,NextSHA string;NextMode uint32;Present bool;Old []byte;Mode,UID,GID uint32}
func hashBytes(data []byte)string{sum:=sha256.Sum256(data);return hex.EncodeToString(sum[:])}
func installArtifact(a InstallArtifact,journal string,rollback bool)error{
    if os.Geteuid()!=0{return ErrInstallPlan};return installArtifactOwned(a,journal,rollback,0)
}
func installArtifactOwned(a InstallArtifact,journal string,rollback bool,owner uint32)error{
    for _,path:=range []string{a.Target,journal}{if !filepath.IsAbs(path)||filepath.Clean(path)!=path{return ErrInstallPlan};st,e:=os.Lstat(filepath.Dir(path));if e!=nil{return e};stat,ok:=st.Sys().(*syscall.Stat_t);if !ok||!st.IsDir()||stat.Uid!=owner||st.Mode().Perm()&0022!=0{return ErrInstallPlan}}
    fd,err:=syscall.Open(journal+".lock",syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0600);if err!=nil{return err};lock:=os.NewFile(uintptr(fd),"artifact lock");defer lock.Close();st,err:=lock.Stat();if err!=nil{return err};stat,ok:=st.Sys().(*syscall.Stat_t)
    if !ok||!st.Mode().IsRegular()||stat.Uid!=owner||stat.Nlink!=1||st.Mode().Perm()!=0600||st.Size()!=0||syscall.Flock(fd,syscall.LOCK_EX|syscall.LOCK_NB)!=nil{return ErrInstallPlan}
    files:=&SSHFile{path:a.Target,owner:owner,lock:lock};journals:=&SSHFile{path:journal,owner:owner,lock:lock}
    actual,info,readErr:=files.readFile(a.Target,1048576,false);if readErr!=nil&&!os.IsNotExist(readErr){return readErr};present:=readErr==nil
    saved,_,err:=journals.readFile(journal,2100000,true);var record artifactJournal
    if os.IsNotExist(err){
        if a.PreviousSHA256==""&&present||a.PreviousSHA256!=""&&(!present||hashBytes(actual)!=a.PreviousSHA256){return errors.New("INSTALL_ARTIFACT_CHANGED")}
        if rollback{return nil}
        record=artifactJournal{Version:1,Target:a.Target,NextSHA:a.SHA256,NextMode:a.Mode,Present:present,Old:actual,UID:owner,GID:uint32(os.Getegid())}
        if present{stat:=info.Sys().(*syscall.Stat_t);record.Mode=uint32(info.Mode().Perm());record.UID=stat.Uid;record.GID=stat.Gid}
        data,_:=json.Marshal(record);if err=journals.replace(journal,data,0600,owner,uint32(os.Getegid()));err!=nil{return err}
    }else if err!=nil{return err}else{
        decoder:=json.NewDecoder(bytes.NewReader(saved));decoder.DisallowUnknownFields();if decoder.Decode(&record)!=nil||decoder.Decode(new(any))!=io.EOF{return ErrInstallPlan}
    }
    if record.Version!=1||record.Target!=a.Target||record.NextSHA!=a.SHA256||record.NextMode!=a.Mode||record.UID!=owner||record.Present!=(a.PreviousSHA256!="")||record.Present&&hashBytes(record.Old)!=a.PreviousSHA256||!record.Present&&len(record.Old)!=0{return ErrInstallPlan}
    oldMatches:=!present&&!record.Present||present&&record.Present&&bytes.Equal(actual,record.Old)&&uint32(info.Mode().Perm())==record.Mode&&info.Sys().(*syscall.Stat_t).Gid==record.GID
    newMatches:=present&&hashBytes(actual)==a.SHA256&&uint32(info.Mode().Perm())==a.Mode&&info.Sys().(*syscall.Stat_t).Gid==uint32(os.Getegid())
    if !oldMatches&&!newMatches{return errors.New("INSTALL_ARTIFACT_CHANGED")}
    if rollback{
        if oldMatches{return nil}
        if record.Present{return files.replace(a.Target,record.Old,os.FileMode(record.Mode),record.UID,record.GID)}
        if err=os.Remove(a.Target);err!=nil{return err};return files.syncDirectory()
    }
    if newMatches{return nil}
    data,_,err:=files.readFile(a.Source,1048576,false);if err!=nil||hashBytes(data)!=a.SHA256{return ErrInstallPlan}
    return files.replace(a.Target,data,os.FileMode(a.Mode),owner,uint32(os.Getegid()))
}
