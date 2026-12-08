package core

import (
    "agenux-cli/internal/identity"
    "agenux-cli/internal/session"
    "context"
    "encoding/json"
    "errors"
)

var errProjectBusy=errors.New("Project busy")
func (s *Server) projectCall(ctx context.Context,p identity.Principal,method string,params map[string]json.RawMessage)(any,error){
    if method=="project.list"{
        archived,e:=archiveParam(params,false);if e!=nil{return nil,e};rows,e:=s.sessions.Projects(p);if e!=nil{return nil,e};names:=[]string{}
        for _,v:=range rows{if !v.Pending&&v.Archived==archived{names=append(names,v.Name)}};return names,nil
    }
    // Same order as terminal launch/archive/delete: registry then metadata.
    if s.terminals!=nil{s.terminals.mu.Lock();defer s.terminals.mu.Unlock()}
    name:=stringParam(params,"name")
    if method=="project.create"{
        if s.provisionProject==nil||s.projectDirectory==nil{return nil,errUnsupported}
        project,e:=s.sessions.ReserveProject(p,name);if e!=nil{return nil,e}
        path,e:=s.projectDirectory(p,project.ID);if e!=nil{return nil,e}
        if e=s.provisionProject(ctx,p,project.ID);e!=nil{return nil,e}
        if e=s.sessions.ReadyProject(p,project.ID);e!=nil{return nil,e}
        return map[string]any{"name":project.Name,"path":path},nil
    }
    project,e:=s.sessions.ProjectNamed(p,name);if e!=nil{return nil,e}
    rows,e:=s.sessions.List(p);if e!=nil{return nil,e}
    if s.terminals!=nil{for _,row:=range rows{if row.ProjectID==project.ID{if s.terminals.exclusive[p.ID+":"+row.ID]!=""{return nil,errProjectBusy};if s.terminals.turns[p.ID+":"+row.ID]!=nil{return nil,errProjectBusy};if job:=s.terminals.jobs[p.ID+":"+row.ID];job!=nil&&!job.Snapshot().Finished{return nil,errProjectBusy}}}}
    if method=="project.archive"{archived,e:=archiveParam(params,true);if e!=nil{return nil,e};e=s.sessions.ArchiveProject(p,project.ID,archived);return map[string]any{"name":project.Name,"archived":archived},e}
    if method=="project.delete"{return map[string]any{},s.sessions.DeleteProject(p,project.ID)}
    return nil,session.ErrProject
}
