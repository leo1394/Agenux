package main

import (
    "agenux-cli/internal/deployment"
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

// A journaled, administrator-owned pointer selects the immutable production
// configuration. Invalid pointers never fall back to the legacy config.
func resolvedManagementBase(base,name string,owner uint32)(string,error){
    var raw json.RawMessage
    if err:=readTrustedManagementConfig(filepath.Join(base,"production.json"),owner,&raw);err!=nil{if os.IsNotExist(err){return base,nil};return "",err}
    var binding deployment.ManagementBinding;d:=json.NewDecoder(bytes.NewReader(raw));d.DisallowUnknownFields()
    if d.Decode(&binding)!=nil||d.Decode(new(any))!=io.EOF||binding.Version!=1||binding.Instance!=name||!deploymentDigest.MatchString(binding.ConfigSHA256)||!filepath.IsAbs(binding.Config)||filepath.Clean(binding.Config)!=binding.Config||filepath.Base(binding.Config)!="config.json"{return "",errors.New("invalid production management binding")}
    if err:=trustedDiscoveryPath(filepath.Dir(binding.Config),owner);err!=nil{return "",err}
    // Hash the exact file bytes, including trailing whitespace, through the
    // same no-follow reader rather than normalizing JSON before comparison.
    content,err:=readManagementBindingBytes(binding.Config,owner);if err!=nil{return "",err};sum:=sha256.Sum256(content)
    if hex.EncodeToString(sum[:])!=binding.ConfigSHA256{return "",errors.New("production management configuration changed")}
    var header struct{Version int;Scope string;Core struct{InstanceName string}}
    if json.Unmarshal(content,&header)!=nil||header.Version!=2||header.Scope!="production"||header.Core.InstanceName!=name{return "",errors.New("production management instance mismatch")}
    return filepath.Dir(binding.Config),nil
}

func readManagementBindingBytes(path string,owner uint32)([]byte,error){
    fd,err:=syscall.Open(path,syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0);if err!=nil{return nil,err};f:=os.NewFile(uintptr(fd),path);defer f.Close()
    st,err:=f.Stat();if err!=nil{return nil,err};if !st.Mode().IsRegular()||st.Sys().(*syscall.Stat_t).Uid!=owner||st.Mode().Perm()&0022!=0||st.Size()>65536{return nil,errors.New("unsafe management binding target")}
    return io.ReadAll(io.LimitReader(f,65537))
}
