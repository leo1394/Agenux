package adapter

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "agenux-cli/internal/store"
    "context"
    "errors"
    "os"
    "path/filepath"
    "reflect"
    "sync/atomic"
    "testing"
)
func fixture(t *testing.T)(*store.Store,*session.Repository,identity.Principal,string){
    t.Helper();home:=t.TempDir();os.Chmod(home,0700);s,err:=store.OpenCandidate(home);if err!=nil{t.Fatal(err)};t.Cleanup(func(){s.Close()})
    repo,err:=session.New(s,"00000000-0000-4000-8000-000000000001");if err!=nil{t.Fatal(err)}
    p:=identity.Principal{ID:"00000000-0000-4000-8000-000000000002",Username:"fixture"};id,err:=repo.Open(p);if err!=nil{t.Fatal(err)};return s,repo,p,id
}
func profile()Profile{return Profile{Type:"opencode",Executable:"/opt/agent/opencode",DataRoot:"/isolated/agent",Environment:[]string{"HOME=/isolated/home","TERM=xterm-256color"}}}
func TestNativeBindingStableAcrossAdapterRecreation(t *testing.T){
    s,r,p,id:=fixture(t);calls:=0;create:=func(context.Context,Plan)(string,error){calls++;return "ses_fixture",nil}
    a,err:=New(s,r,profile(),create);if err!=nil{t.Fatal(err)}
    first,err:=a.Plan(context.Background(),p,id);if err!=nil{t.Fatal(err)}
    a,err=New(s,r,profile(),create);if err!=nil{t.Fatal(err)};second,err:=a.Plan(context.Background(),p,id)
    if err!=nil||calls!=1||!reflect.DeepEqual(first,second){t.Fatal(calls,err)}
    if first.NativeID!="ses_fixture"||!reflect.DeepEqual(first.Args,[]string{"--session","ses_fixture"}){t.Fatal(first)}
    first.Environment[0]="changed";third,err:=a.Plan(context.Background(),p,id);if err!=nil||third.Environment[0]=="changed"{t.Fatal("mutable profile")}
    other:=p;other.ID="00000000-0000-4000-8000-000000000003"
    if _,err=a.Plan(context.Background(),other,id);!errors.Is(err,session.ErrNotFound){t.Fatal(err)}
    changed:=profile();changed.Executable="/other/opencode";a,_=New(s,r,changed,create)
    if _,err=a.Plan(context.Background(),p,id);err!=ErrBinding{t.Fatal(err)}
}
func TestPendingCreationNeverAutomaticallyRetries(t *testing.T){
    s,r,p,id:=fixture(t);var calls atomic.Int32;entered:=make(chan struct{});release:=make(chan struct{})
    create:=func(context.Context,Plan)(string,error){calls.Add(1);close(entered);<-release;return "",errors.New("ambiguous network failure")}
    a,_:=New(s,r,profile(),create);result:=make(chan error,1);go func(){_,err:=a.Plan(context.Background(),p,id);result<-err}();<-entered
    b,_:=New(s,r,profile(),create);if _,err:=b.Plan(context.Background(),p,id);err!=ErrUncertain{t.Fatal(err)}
    close(release);if err:=<-result;err!=ErrUncertain{t.Fatal(err)}
    if _,err:=b.Plan(context.Background(),p,id);err!=ErrUncertain||calls.Load()!=1{t.Fatal(err,calls.Load())}
}
func TestPiPlanDoesNotInheritEnvironment(t *testing.T){
    s,r,p,id:=fixture(t);cfg:=Profile{Type:"pi",Executable:"/opt/bun",PiEntry:"/opt/pi/cli.js",Bridge:"/opt/agenux/bridge.ts",DataRoot:"/isolated/data",Environment:[]string{}}
    a,err:=New(s,r,cfg,nil);if err!=nil{t.Fatal(err)};plan,err:=a.Plan(context.Background(),p,id);if err!=nil{t.Fatal(err)}
    expected:=[]string{cfg.PiEntry,"-e",cfg.Bridge,"--session",filepath.Join(cfg.DataRoot,p.ID,id,"pi.jsonl")}
    if !reflect.DeepEqual(plan.Args,expected)||len(plan.Environment)!=0{t.Fatal(plan)}
    for _,bad:=range []string{"AGENUX_HOME=/control","LD_PRELOAD=/evil","DYLD_INSERT_LIBRARIES=/evil"}{cfg.Environment=[]string{bad};if _,err=New(s,r,cfg,nil);err!=ErrProfile{t.Fatal(err)}}
}

func TestNativeStorageEnvironmentCannotRebind(t *testing.T){
    s,r,p,id:=fixture(t);create:=func(context.Context,Plan)(string,error){return "ses_fixture",nil}
    cfg:=profile();a,_:=New(s,r,cfg,create);if _,err:=a.Plan(context.Background(),p,id);err!=nil{t.Fatal(err)}
    cfg.Environment=[]string{"HOME=/different/home","TERM=xterm-256color"};a,_=New(s,r,cfg,create)
    if _,err:=a.Plan(context.Background(),p,id);err!=ErrBinding{t.Fatal(err)}
}

func TestArchivedSessionCannotCreateOrResumeNativeBinding(t *testing.T){
    s,r,p,id:=fixture(t);calls:=0
    a,err:=New(s,r,profile(),func(context.Context,Plan)(string,error){calls++;return "ses_archive",nil});if err!=nil{t.Fatal(err)}
    if err=r.Archive(p,id,true);err!=nil{t.Fatal(err)}
    if _,err=a.Plan(context.Background(),p,id);err!=session.ErrArchived||calls!=0{t.Fatal(err,calls)}
    if err=r.Archive(p,id,false);err!=nil{t.Fatal(err)}
    if _,err=a.Plan(context.Background(),p,id);err!=nil{t.Fatal(err)}
    if err=r.Archive(p,id,true);err!=nil{t.Fatal(err)}
    if _,err=a.Plan(context.Background(),p,id);err!=session.ErrArchived||calls!=1{t.Fatal(err,calls)}
}

func TestProjectWorkingDirectoryKeepsPiJournalAndOpenCodeBinding(t *testing.T){
    for _,kind:=range []string{"pi","opencode"}{t.Run(kind,func(t *testing.T){
        s,r,p,_:=fixture(t);project,e:=r.ReserveProject(p,"shared");if e!=nil{t.Fatal(e)};if e=r.ReadyProject(p,project.ID);e!=nil{t.Fatal(e)}
        id,e:=r.OpenProject(p,"shared");if e!=nil{t.Fatal(e)};cfg:=profile();cfg.Type=kind;if kind=="pi"{cfg.PiEntry="/opt/pi.js";cfg.Bridge="/opt/bridge.ts"}
        cwd:=filepath.Join(cfg.DataRoot,p.ID,"projects",project.ID);calls:=0
        a,e:=New(s,r,cfg,func(_ context.Context,plan Plan)(string,error){calls++;if plan.Directory!=cwd||plan.ProjectID!=project.ID{t.Error("creator used session cwd")};return "ses_project",nil});if e!=nil{t.Fatal(e)}
        plan,e:=a.Plan(context.Background(),p,id);if e!=nil||plan.Directory!=cwd||plan.ProjectID!=project.ID{t.Fatal(plan,e)}
        if kind=="pi"&&plan.Args[4]!=filepath.Join(cfg.DataRoot,p.ID,id,"pi.jsonl"){t.Fatal("journal moved into shared project")}
        again,e:=a.Plan(context.Background(),p,id);if e!=nil||!reflect.DeepEqual(plan,again){t.Fatal(e)}
        if kind=="opencode"&&calls!=1{t.Fatal(calls)}
        if e=r.ArchiveProject(p,project.ID,true);e!=nil{t.Fatal(e)}
        if _,e=a.Plan(context.Background(),p,id);e!=session.ErrArchived{t.Fatal(e)}
    })}
}

func TestMigratedExternalBindingCannotCreateManagedSession(t *testing.T){
    s,r,p,id:=fixture(t);calls:=0
    a,err:=New(s,r,profile(),func(context.Context,Plan)(string,error){calls++;return "ses_wrong",nil});if err!=nil{t.Fatal(err)}
    if err=s.Update(func(tx *store.Tx)error{return tx.Write("external-"+id+".json",[]byte(`{"origin":"external-service"}`))});err!=nil{t.Fatal(err)}
    if _,err=a.Plan(context.Background(),p,id);err==nil||err.Error()!="EXTERNAL_ADAPTER_REQUIRED"||calls!=0{t.Fatal("external binding fell through",err,calls)}
    if err=s.Update(func(tx *store.Tx)error{_,e:=tx.Read("native-"+id+".json",4096,0600);if !os.IsNotExist(e){t.Fatal("managed binding created",e)};return nil});err!=nil{t.Fatal(err)}
}

func TestHistoryPlanNeverCreatesAndAllowsArchivedBinding(t *testing.T){
    state,repo,owner,sid:=fixture(t);calls:=0;n,err:=New(state,repo,profile(),func(context.Context,Plan)(string,error){calls++;return "ses_history",nil});if err!=nil{t.Fatal(err)}
    if _,err=n.ExistingPlan(context.Background(),owner,sid);!os.IsNotExist(err)||calls!=0{t.Fatal("read created native",err,calls)}
    first,err:=n.Plan(context.Background(),owner,sid);if err!=nil{t.Fatal(err)};if err=repo.Archive(owner,sid,true);err!=nil{t.Fatal(err)}
    existing,err:=n.ExistingPlan(context.Background(),owner,sid);if err!=nil||!reflect.DeepEqual(first,existing)||calls!=1{t.Fatal("archive history binding",err,calls)}
    foreign:=owner;foreign.ID="eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee";if _,err=n.ExistingPlan(context.Background(),foreign,sid);err!=session.ErrNotFound{t.Fatal("foreign read",err)}
}
