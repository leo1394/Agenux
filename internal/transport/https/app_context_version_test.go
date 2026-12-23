package consumerhttp

import (
    "agenux-cli/internal/core"
    "testing"
)

func TestAppContextIntersection(t *testing.T){
    modern:=core.Capabilities{AppContext:true,AppContextVersion:2}
    c:=modern
    intersect(&c,modern)
    if !c.AppContext||c.AppContextVersion!=2{t.Fatal(c)}
    intersect(&c,core.Capabilities{AppContext:true})
    intersect(&c,modern)
    if !c.AppContext||c.AppContextVersion!=0{t.Fatal("old backend must retain v1 only")}
    intersect(&c,core.Capabilities{})
    if c.AppContext||c.AppContextVersion!=0{t.Fatal("unsupported")}
}
