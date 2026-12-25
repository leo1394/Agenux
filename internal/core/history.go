package core

import (
    "agenux-cli/internal/adapter"
    "agenux-cli/internal/identity"
    "agenux-cli/internal/terminal"
    "agenux-cli/internal/transport/a2x"
    "context"
    "encoding/json"
    "errors"
)
func (s *Server) advertisedMethods()[]string{
    result:=append([]string{},methods...)
    if s.terminals!=nil&&terminal.ViewportsEnabled(){result=append(result,"terminal.snapshot","terminal.scrollback")}
    if s.grant!=nil{result=append(result,"tasks.submit","tasks.get","tasks.complete")};if s.terminals!=nil{result=append(result,"session.recover","terminal.open","terminal.input","terminal.resize","terminal.read","terminal.detach","terminal.control.acquire","terminal.control.release","session.stop")};if s.nativeTurn!=nil{result=append(result,"message/send","task.send","task.cancel")};if s.tasks!=nil{result=append(result,"grant.create","grant.revoke","tasks.get","tasks.list","delegated.call")};if s.imports!=nil{result=append(result,"session.discover","session.import")};if s.extension!=nil{if adapter.Lookup(s.config.AgentType).Protocol()!=adapter.ThreadProtocol{result=append(result,"composer.catalog")};if adapter.Lookup(s.config.AgentType).Skills{result=append(result,"skill.search","skill.install","plugins.list","plugins.info","plugins.search","plugins.install","plugins.enable","plugins.disable","plugins.update","plugins.remove")}};if s.nativeHistory!=nil{result=append(result,"session.history")};if s.external!=nil{result=append(result,"session.external.list","session.external.attach")};return result
}
func (s *Server) historyCall(ctx context.Context,owner identity.Principal,p map[string]json.RawMessage)(any,error){
    if s.nativeHistory==nil{return nil,errUnsupported}
    sid:=stringParam(p,"sessionId");if _,err:=s.sessions.Find(owner,sid);err!=nil{return nil,err}
    var before *int
    if raw:=p["before"];len(raw)>0&&string(raw)!="null"{var value int;if json.Unmarshal(raw,&value)!=nil||value<0{return nil,errTerminalParams};before=&value}
    return s.nativeHistory(ctx,owner,sid,before)
}

var errHistorySize=errors.New("HISTORY_MESSAGE_TOO_LARGE")

// The private broker allows larger pages than the public JSON-line a2x.
// Keep the newest whole messages and advance the absolute cursor by exactly
// the number deferred. Account for JSON escaping, the request ID and newline.
func fitHistoryPage(page adapter.HistoryPage,id json.RawMessage)(adapter.HistoryPage,error){
    base:=0
    if page.Next!=nil{base=*page.Next}
    end:=len(page.Messages)
    if base<0||base>100000-end{return adapter.HistoryPage{},adapter.ErrHistory}
    remaining,err:=a2x.ResultBudget(id,adapter.HistoryPage{Messages:[]adapter.HistoryMessage{},Next:&base})
    if err!=nil{return adapter.HistoryPage{},adapter.ErrHistory}
    for i:=end-1;i>=0;i--{
        raw,err:=json.Marshal(page.Messages[i]);if err!=nil{return adapter.HistoryPage{},adapter.ErrHistory}
        remaining-=len(raw)+1
        if remaining>=0{continue}
        if i==end-1{return adapter.HistoryPage{},errHistorySize}
        next:=base+i+1
        page.Messages=page.Messages[i+1:];page.Next=&next
        break
    }
    return page,nil
}
