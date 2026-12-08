package main

import (
    "agenux-cli/internal/core"
    "agenux-cli/internal/identity"
    "testing"
)
const deploymentTestPrincipal="11111111-1111-4111-8111-111111111111"

func TestProductionScopeCannotBeEnabledByCandidateNameOrBoolean(t *testing.T){
    c:=candidateDeployment{Version:1,Core:core.Config{InstanceName:"go-accept-fixture"}}
    if !validDeploymentScope(c){t.Fatal("candidate rejected")};c.Core.InstanceName="default";if validDeploymentScope(c){t.Fatal("unversioned production accepted")}
    c.Version=2;c.Scope="production";if validDeploymentScope(c){t.Fatal("missing fixed identities accepted")}
    c.Principals=[]identity.Principal{{ID:deploymentTestPrincipal,UID:501,Username:"fixture"}};c.Pins=map[string]string{"/fixed":"hash"};if !validDeploymentScope(c){t.Fatal("production schema rejected")}
    c.Core.InstanceName="go-accept-fixture";if validDeploymentScope(c){t.Fatal("mixed scope accepted")}
}
func TestPrincipalPlanRequiresExactMappings(t *testing.T){
    a:=[]identity.Principal{{ID:deploymentTestPrincipal,UID:501,Username:"fixture"}}
    if !sameDeploymentPrincipals(a,a){t.Fatal("same mapping rejected")};b:=append([]identity.Principal{},a...);b[0].UID=502;if sameDeploymentPrincipals(a,b){t.Fatal("UID rebind accepted")};b[0]=a[0];b[0].Username="replacement";if sameDeploymentPrincipals(a,b){t.Fatal("username rebind accepted")};if sameDeploymentPrincipals(a,append(a,a...)){t.Fatal("extra identity accepted")}
}
