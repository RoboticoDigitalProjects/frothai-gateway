package main
import "testing"
func TestMemberManagementMatrix(t *testing.T){
 for _, tc:=range []struct{actor,current,next string;allowed bool}{
 {"owner","admin","developer",true},{"owner","developer","admin",true},
 {"admin","developer","developer",true},{"admin","","developer",true},
 {"admin","","admin",false},{"admin","admin","developer",false},{"admin","owner","developer",false},
 {"developer","developer","developer",false},{"viewer","","developer",false},
 } {t.Run(tc.actor+tc.current+tc.next,func(t *testing.T){allowed:=true;func(){defer func(){if recover()!=nil{allowed=false}}();checkMemberManagement(Obj{"role":tc.actor},tc.current,tc.next)}();if allowed!=tc.allowed{t.Fatalf("allowed=%v wanted=%v",allowed,tc.allowed)}})}
 if normalizedMemberRole("user")!="developer" {t.Fatal("user alias")}
}
