package adapter

import (
    "agenux-cli/internal/identity"
    "bytes"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "path/filepath"
    "regexp"
    "reflect"
    "strings"
    "time"
    "unicode/utf8"
)
var ErrHistoryConfig=errors.New("INVALID_HISTORY_CONFIGURATION")
var ErrHistorySource=errors.New("INVALID_HISTORY_SOURCE")
var ErrHistoryBusy=errors.New("EXTERNAL_SESSION_BUSY")
var ErrImportUnsupported=errors.New("IMPORT_UNSUPPORTED")
var ErrImportFailed=errors.New("HISTORY_IMPORT_FAILED")
var ErrImportDeleted=errors.New("HISTORY_SOURCE_DELETED")
var ErrImportConflict=errors.New("HISTORY_SOURCE_CONFLICT")
var historySourceID=regexp.MustCompile(`^[-\w]{1,64}$`)
var historyDigest=regexp.MustCompile(`^[a-f0-9]{64}$`)
type HistorySource struct{ID string `json:"id"`;Principal string `json:"principalId"`;Instance string `json:"instanceId"`;Type string `json:"type"`;State string `json:"state"`;Root string `json:"root"`;File string `json:"file"`;SHA256 string `json:"sha256"`}
func ValidateHistorySource(s HistorySource)error{if !historySourceID.MatchString(s.ID)||!identity.ValidPrincipalID(s.Principal)||!identity.ValidPrincipalID(s.Instance)||(s.Type!="pi"&&s.Type!="opencode")||!absolute(s.Root)||s.File==""||s.File=="."||s.File==".."||strings.HasPrefix(s.File,".")||strings.ContainsAny(s.File,"/\\\x00")||!historyDigest.MatchString(s.SHA256){return ErrHistoryConfig};return nil}
func HistorySourceKey(s HistorySource)string{var encoded bytes.Buffer;encoder:=json.NewEncoder(&encoded);encoder.SetEscapeHTML(false);encoder.Encode([]string{s.Instance,s.Principal,s.Root,s.File});raw:=bytes.TrimSuffix(encoded.Bytes(),[]byte{'\n'});raw=bytes.ReplaceAll(raw,[]byte(`\u2028`),[]byte("\u2028"));raw=bytes.ReplaceAll(raw,[]byte(`\u2029`),[]byte("\u2029"));sum:=sha256.Sum256(raw);return hex.EncodeToString(sum[:])}
func HistorySessionID(s HistorySource)string{key:=HistorySourceKey(s);return key[:8]+"-"+key[8:12]+"-"+key[12:16]+"-"+key[16:20]+"-"+key[20:32]}
func ValidateSnapshot(source HistorySource,raw []byte)error{if ValidateHistorySource(source)!=nil{return ErrHistoryConfig};if source.State!="snapshot"{return ErrHistoryBusy};if len(raw)>8388608||!utf8.Valid(raw){return ErrHistorySource};hash:=sha256.Sum256(raw);if hex.EncodeToString(hash[:])!=source.SHA256{return ErrHistoryBusy};_,_,err:=CloneHistory(source.Type,raw,HistorySourceKey(source),HistorySessionID(source),"/validation");return err}
func CloneHistory(kind string,raw []byte,seed,sid,directory string)([]byte,string,error){
    if len(raw)>8388608||!utf8.Valid(raw)||!identity.ValidPrincipalID(sid)||!absolute(directory){return nil,"",ErrHistorySource}
    if kind=="pi"{
        lines:=bytes.Split(raw,[]byte{'\n'});records:=[]map[string]json.RawMessage{};for _,line:=range lines{if len(bytes.TrimSpace(line))==0{continue};var record map[string]json.RawMessage;if json.Unmarshal(line,&record)!=nil||record==nil{return nil,"",ErrHistorySource};records=append(records,record);if len(records)>100000{return nil,"",ErrHistorySource}}
        if len(records)==0||rawString(records[0],"type")!="session"||rawString(records[0],"id")==""{return nil,"",ErrHistorySource};records[0]["id"],_=json.Marshal(sid);records[0]["cwd"],_=json.Marshal(directory);var output bytes.Buffer;for _,record:=range records{if json.NewEncoder(&output).Encode(record)!=nil{return nil,"",ErrHistorySource}};return output.Bytes(),"pi.jsonl",nil
    }
    if kind!="opencode"{return nil,"",ErrImportUnsupported};var export struct{Info map[string]json.RawMessage `json:"info"`;Messages []struct{Info map[string]json.RawMessage `json:"info"`;Parts []map[string]json.RawMessage `json:"parts"`} `json:"messages"`}
    decoder:=json.NewDecoder(bytes.NewReader(raw));if decoder.Decode(&export)!=nil||decoder.Decode(new(any))!=io.EOF||export.Info==nil||!strings.HasPrefix(rawString(export.Info,"version"),"1.")||rawString(export.Info,"id")==""||export.Messages==nil||len(export.Messages)>10000{return nil,"",ErrImportUnsupported}
    old:=rawString(export.Info,"id");native:=clonedID("ses",seed);messages:=[]map[string]any{};ids:=map[string]string{};parts:=map[string]bool{}
    for _,row:=range export.Messages{id:=rawString(row.Info,"id");role:=rawString(row.Info,"role");if id==""||ids[id]!=""||rawString(row.Info,"sessionID")!=old||(role!="user"&&role!="assistant")||row.Parts==nil{return nil,"",ErrImportUnsupported};ids[id]=clonedID("msg",seed+"\x00"+id)}
    for _,row:=range export.Messages{
        input:=row.Info;role:=rawString(input,"role");info:=map[string]any{};for _,key:=range []string{"role","time","agent","model","modelID","providerID","mode","cost","tokens","finish","variant","system"}{if v,ok:=input[key];ok{info[key]=v}}
        for _,key:=range []string{"summary","format","tools"}{if _,ok:=input[key];ok{return nil,"",ErrImportUnsupported}}
        info["id"]=ids[rawString(input,"id")];info["sessionID"]=native
        if role=="assistant"{var timing map[string]json.RawMessage;var completed float64;if json.Unmarshal(input["time"],&timing)!=nil||len(timing["completed"])==0||string(timing["completed"])=="null"||json.Unmarshal(timing["completed"],&completed)!=nil||ids[rawString(input,"parentID")]==""{return nil,"",ErrImportUnsupported};info["parentID"]=ids[rawString(input,"parentID")];info["path"]=map[string]string{"cwd":directory,"root":directory}}
        copied:=[]map[string]any{};for _,part:=range row.Parts{id:=rawString(part,"id");var text string;if rawString(part,"type")!="text"||id==""||parts[id]||rawString(part,"sessionID")!=old||rawString(part,"messageID")!=rawString(input,"id")||json.Unmarshal(part["text"],&text)!=nil||string(part["text"])=="null"{return nil,"",ErrImportUnsupported};parts[id]=true;p:=map[string]any{"id":clonedID("prt",seed+"\x00"+id),"sessionID":native,"messageID":info["id"],"type":"text","text":text};if v,ok:=part["time"];ok{p["time"]=v};copied=append(copied,p)}
        messages=append(messages,map[string]any{"info":info,"parts":copied})
    }
    title:=rawString(export.Info,"title");if title==""{title="Imported session"};if len([]rune(title))>200{title=string([]rune(title)[:200])};now:=time.Now().UnixMilli()
    output:=map[string]any{"info":map[string]any{"id":native,"slug":"agenux-import","projectID":"global","directory":directory,"title":title,"version":rawString(export.Info,"version"),"time":map[string]int64{"created":now,"updated":now}},"messages":messages};data,err:=json.Marshal(output);return data,native,err
}
func rawString(row map[string]json.RawMessage,key string)string{var value string;json.Unmarshal(row[key],&value);return value}
func clonedID(prefix,seed string)string{hash:=sha256.Sum256([]byte(seed));return fmt.Sprintf("%s_%s",prefix,hex.EncodeToString(hash[:])[:26])}
func HistoryDirectory(profile Profile,principal,sid string)string{return filepath.Join(profile.DataRoot,principal,sid)}

func(d Definition)ImportFilename()(string,error){
    if d.Imports{
        switch d.Protocol(){
        case BridgeProtocol:return "pi.jsonl",nil
        case SessionAPI:return "opencode-export.json",nil
        }
    }
    return "",ErrImportUnsupported
}

func(d Definition)SameImport(existing,payload []byte,native,directory string)bool{
    if !d.Imports{return false}
    if d.Protocol()==BridgeProtocol{return bytes.Equal(existing,payload)}
    if d.Protocol()!=SessionAPI{return false}
    var a,b map[string]json.RawMessage
    if json.Unmarshal(existing,&a)!=nil||json.Unmarshal(payload,&b)!=nil{return false}
    var x,y any
    if json.Unmarshal(a["messages"],&x)!=nil||json.Unmarshal(b["messages"],&y)!=nil||!reflect.DeepEqual(x,y){return false}
    var info struct{ID,Directory string}
    return json.Unmarshal(a["info"],&info)==nil&&info.ID==native&&info.Directory==directory
}

func(d Definition)FinishImport(path,native string,payload []byte,run func(...string)([]byte,error))error{
    if !d.Imports{return ErrImportUnsupported}
    if d.Protocol()==BridgeProtocol{return nil}
    if d.Protocol()!=SessionAPI||run==nil{return ErrImportUnsupported}
    if _,err:=run("import",path);err!=nil{return err}
    exported,err:=run("export",native);if err!=nil{return err}
    var actual,expected struct{Info struct{ID,Directory string};Messages any}
    if json.Unmarshal(exported,&actual)!=nil||json.Unmarshal(payload,&expected)!=nil||actual.Info!=expected.Info||!reflect.DeepEqual(actual.Messages,expected.Messages){return ErrImportFailed}
    return nil
}
