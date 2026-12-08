package task

import (
    "encoding/json"
    "testing"
    "strings"
)
func TestMessageBoundary(t *testing.T){
    raw:=json.RawMessage(`{"messageId":"one","role":"ROLE_USER","parts":[{"text":"hello","untrusted":"discard"},{"data":{"count":2}}]}`)
    message,text,dispatch,err:=parseMessage(raw,nil);if err!=nil||text!="hello\n{\"count\":2}"||dispatch!=nil{t.Fatal(text,err)}
    if _,ok:=message.Parts[0]["untrusted"];ok{t.Fatal("unknown part field persisted")}
    for _,bad:=range []string{`{"messageId":"x","role":"ROLE_AGENT","parts":[{"text":"x"}]}`,`{"messageId":"x","role":"ROLE_USER","parts":[{"text":"x","raw":"eA=="}]}`,`{"messageId":"x","role":"ROLE_USER","parts":[{"url":"https://example.invalid/secret"}]}`} {if _,_,_,err=parseMessage(json.RawMessage(bad),nil);err==nil{t.Fatal("invalid input accepted")}}
}
func TestRawTextAndMediaTypeDecoded(t *testing.T){
    _,text,_,err:=parseMessage(json.RawMessage(`{"messageId":"one","role":"ROLE_USER","parts":[{"raw":"aGVsbG8=","mediaType":"text/plain"}]}`),nil)
    if err!=nil||text!="hello"{t.Fatal("raw decoding",text,err)}
    if _,_,_,err=parseMessage(json.RawMessage(`{"messageId":"one","role":"ROLE_USER","parts":[{"raw":"aGVsbG8=","mediaType":"image/png"}]}`),map[string]bool{"image/png":true});err!=ErrA2AInput{t.Fatal("bad media accepted",err)}
}
func TestMessageAtomicDedupAndContinuation(t *testing.T){
    l,_:=testLedger(t);g:=issue(t,l)
    raw:=json.RawMessage(`{"messageId":"first","role":"ROLE_USER","parts":[{"text":"hello"}]}`)
    first,err:=l.SubmitMessage(owner,g.GrantID,g.Credential,raw);if err!=nil{t.Fatal(err)}
    duplicate,err:=l.SubmitMessage(owner,g.GrantID,g.Credential,raw);if err!=nil||duplicate.ID!=first.ID{t.Fatal("message duplicated",err)}
    active,err:=l.Claim();if err!=nil{t.Fatal(err)};if err=l.Finish(active.ID,active.AttemptID,"","PROVIDER_AUTH_REQUIRED","none");err!=nil{t.Fatal(err)}
    next,_:=json.Marshal(map[string]any{"messageId":"second","taskId":first.ID,"contextId":first.ContextID,"role":"ROLE_USER","parts":[]any{map[string]string{"text":"continue"}}})
    queued,err:=l.SubmitMessage(owner,g.GrantID,g.Credential,next);if err!=nil||queued.ID!=first.ID||queued.State!="queued"{t.Fatal("continuation failed",err)}
    second,err:=l.Claim();if err!=nil||second.AttemptID==active.AttemptID||second.AttemptID==""{t.Fatal("attempt not replaced",err)}
    if err=l.Finish(second.ID,active.AttemptID,"late","","none");err!=ErrUnavailable{t.Fatal("old attempt published",err)}
    if err=l.Finish(second.ID,second.AttemptID,"finished","","none");err!=nil{t.Fatal(err)}
    completed,err:=l.Get(owner,first.ID);if err!=nil||completed.State!="completed"||len(completed.Messages)!=2{t.Fatal(err)}
    if _,err=l.SubmitMessage(owner,g.GrantID,g.Credential,json.RawMessage(`{"messageId":"first","role":"ROLE_USER","parts":[{"text":"different"}]}`));err!=ErrA2AInput{t.Fatal("message ID conflict accepted",err)}
}

func TestContextCarriesUserAndAgentHistoryWithinGrant(t *testing.T){
    l,_:=testLedger(t);g:=issue(t,l);other:=issue(t,l)
    first,err:=l.SubmitMessage(owner,g.GrantID,g.Credential,json.RawMessage(`{"messageId":"first","role":"ROLE_USER","parts":[{"text":"prior question"}]}`));if err!=nil{t.Fatal(err)}
    active,err:=l.Claim();if err!=nil{t.Fatal(err)};if err=l.Finish(first.ID,active.AttemptID,"prior answer","","none");err!=nil{t.Fatal(err)}
    raw,_:=json.Marshal(map[string]any{"messageId":"next","contextId":first.ContextID,"role":"ROLE_USER","parts":[]any{map[string]string{"text":"follow up"}}})
    if _,err=l.SubmitMessage(owner,other.GrantID,other.Credential,raw);err!=ErrA2ANotFound{t.Fatal("cross-grant context accepted",err)}
    next,err:=l.SubmitMessage(owner,g.GrantID,g.Credential,raw);if err!=nil{t.Fatal(err)}
    if !strings.Contains(next.Text,"ROLE_USER prior question")||!strings.Contains(next.Text,"ROLE_AGENT prior answer")||!strings.HasSuffix(next.Text,"follow up"){t.Fatal("context history incomplete")}
}
func TestRequiredInputWaitsForContinuationAndRevokes(t *testing.T){
    base,_:=testLedger(t);l,err:=NewWithProfiles(base.state,base.instance,[]Profile{{Name:"report",RequireInput:true}});if err!=nil{t.Fatal(err)}
    g:=issue(t,l);first,err:=l.SubmitMessage(owner,g.GrantID,g.Credential,json.RawMessage(`{"messageId":"first","role":"ROLE_USER","parts":[{"text":"question"}]}`));if err!=nil||first.State!="input"{t.Fatal("input gate missing",err)}
    if active,err:=l.Claim();err!=nil||active.ID!=""{t.Fatal("input task started",err)}
    raw,_:=json.Marshal(map[string]any{"messageId":"continue","taskId":first.ID,"role":"ROLE_USER","parts":[]any{map[string]string{"text":"answer"}}})
    next,err:=l.SubmitMessage(owner,g.GrantID,g.Credential,raw);if err!=nil||next.State!="queued"{t.Fatal(err)}
    active,err:=l.Claim();if err!=nil||active.ID!=first.ID{t.Fatal("continuation not schedulable",err)}
    waiting,err:=l.SubmitMessage(owner,g.GrantID,g.Credential,json.RawMessage(`{"messageId":"waiting","role":"ROLE_USER","parts":[{"text":"second question"}]}`));if err!=nil{t.Fatal(err)}
    if err=l.Revoke(owner,g.GrantID);err!=nil{t.Fatal(err)}
    stopped,err:=l.Get(owner,waiting.ID);if err!=nil||stopped.State!="canceled"{t.Fatal("input task survived revocation",err)}
}
func TestMediaIsFixedProfileScopedAndDeliveredAsData(t *testing.T){
    base,_:=testLedger(t);plain:=issue(t,base)
    raw:=json.RawMessage(`{"messageId":"pdf","role":"ROLE_USER","parts":[{"raw":"JVBERi0xLjQK","mediaType":"application/pdf","filename":"synthetic.pdf"}]}`)
    if _,err:=base.SubmitMessage(owner,plain.GrantID,plain.Credential,raw);err!=ErrA2AContent{t.Fatal("plain profile accepted media",err)}
    l,err:=NewWithProfiles(base.state,base.instance,[]Profile{{Name:"report",InputMedia:[]string{"application/pdf"}}});if err!=nil{t.Fatal(err)}
    task,err:=l.SubmitMessage(owner,plain.GrantID,plain.Credential,raw);if err!=nil{t.Fatal(err)}
    loaded,err:=l.Get(owner,task.ID);if err!=nil{t.Fatal(err)};attachments:=taskAttachments(loaded)
    if len(attachments)!=1||loaded.Text!="[Attached application/pdf]"{t.Fatal("media lost or interpreted")}
    attachments[0]["raw"]=json.RawMessage(`"changed"`)
    unchanged,_:=messageString(loaded.Messages[0].Parts[0],"raw");if unchanged!="JVBERi0xLjQK"{t.Fatal("executor mutated persisted input")}
}
