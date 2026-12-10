package core

import (
    "agenux-cli/internal/identity"
    "context"
    "encoding/json"
)
func (s *Server) advertisedMethods()[]string{
    result:=append([]string{},methods...);if s.terminals!=nil{result=append(result,"session.recover","terminal.open","terminal.input","terminal.resize","terminal.read","terminal.detach","terminal.control.acquire","terminal.control.release","session.stop")};if s.nativeTurn!=nil{result=append(result,"message/send","task.send","task.cancel")};if s.tasks!=nil{result=append(result,"grant.create","grant.revoke","tasks.get","tasks.list","delegated.call")};if s.imports!=nil{result=append(result,"session.discover","session.import")};if s.extension!=nil{result=append(result,"composer.catalog");if s.config.AgentType=="pi"{result=append(result,"skill.search","skill.install")}};if s.nativeHistory!=nil{result=append(result,"session.history")};if s.external!=nil{result=append(result,"session.external.list","session.external.attach")};return result
}
func (s *Server) historyCall(ctx context.Context,owner identity.Principal,p map[string]json.RawMessage)(any,error){
    if s.nativeHistory==nil{return nil,errUnsupported}
    sid:=stringParam(p,"sessionId");if _,err:=s.sessions.Find(owner,sid);err!=nil{return nil,err}
    var before *int
    if raw:=p["before"];len(raw)>0&&string(raw)!="null"{var value int;if json.Unmarshal(raw,&value)!=nil||value<0{return nil,errTerminalParams};before=&value}
    return s.nativeHistory(ctx,owner,sid,before)
}
