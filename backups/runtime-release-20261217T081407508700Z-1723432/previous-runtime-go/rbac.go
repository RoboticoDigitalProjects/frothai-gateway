package main

// Retain persisted role identifiers for existing users and worker snapshots.
func normalizedMemberRole(role string) string {
 if role == "user" { return "developer" }
 return role
}
func checkMemberManagement(who Obj, current, requested string) {
 if str(who["role"]) == "owner" { return }
 if str(who["role"]) != "admin" { fail(403,"Administrator access required") }
 if current == "owner" || current == "admin" || requested == "admin" || requested == "owner" {
  fail(403,"Only the Super Admin can manage administrators")
 }
}
