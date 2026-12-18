package adapter

// ApplicationMode selects the sandbox for a managed CLI.
type ApplicationMode uint8
const (
    Disabled ApplicationMode=iota
    SandboxCLI
    HeadlessCLI
    RestrictedGateway
)
type ApplicationContract struct{
    Mode ApplicationMode
    DefaultModel,ModelPolicy string
    HostTools,Checkpoint,Prewarm bool
}

func(d Definition)Application()ApplicationContract{
    switch d.Text{
    case TextPi,TextOpenCode:return ApplicationContract{Mode:SandboxCLI}
    case TextHeadless:return ApplicationContract{Mode:HeadlessCLI}
    case TextCodex:m:=d.Models();return ApplicationContract{Mode:RestrictedGateway,DefaultModel:m.Baseline,ModelPolicy:m.Policy,HostTools:true,Checkpoint:true,Prewarm:true}
    }
    return ApplicationContract{}
}

type NativeProtocol uint8
const (
    TerminalProtocol NativeProtocol=iota
    BridgeProtocol
    SessionAPI
    ThreadProtocol
)

func(d Definition)Protocol()NativeProtocol{return d.protocol}
func(d Definition)UsesBridge()bool{return d.protocol==BridgeProtocol}

func(d Definition)StorageEntry(key string)(StorageDirectory,bool){
    for _,dir:=range d.Storage(){if dir.Key==key{return dir,true}}
    return StorageDirectory{},false
}

type StorageDirectory struct{Key,Directory string}

// Storage is the adapter's allowlist of private directories. The broker
// chooses their absolute locations and the operating system identity.
func(d Definition)Storage()[]StorageDirectory{
    switch{
    case d.ConfigKey!="":return []StorageDirectory{{d.ConfigKey,d.ConfigDir}}
    case d.UsesBridge():return []StorageDirectory{{"PI_CODING_AGENT_DIR",".pi-config"}}
    case d.Protocol()==SessionAPI:return []StorageDirectory{{"XDG_DATA_HOME",".xdg-data"},{"XDG_CONFIG_HOME",".xdg-config"}}
    }
    return nil
}

// The adapter chooses model names and ordering. Only the broker accesses
// the trusted state directory and runs the restricted catalogue process.
type ModelStrategy struct{
    Policy,StateKey,Baseline string
    Valid func(string)bool
    Newer func(string,string)bool
}

func(d Definition)Models()ModelStrategy{
    if d.Text==TextCodex{return ModelStrategy{FollowAstra,"codex-astra",AstraBaseline,ValidAstra,NewerAstra}}
    return ModelStrategy{}
}
func(m ModelStrategy)Select(current,configured string,catalogue func(string)(string,error))(string,error){
    if m.Valid==nil||!m.Valid(current)||!m.Valid(configured){return "",ErrBinding}
    if m.Newer(configured,current){current=configured}
    next,err:=catalogue(current);if err!=nil{return "",err}
    if !m.Valid(next)||m.Newer(current,next){return "",ErrBinding}
    return next,nil
}
