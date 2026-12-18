package main

import (
	"net/http"
	"strings"
)

const serviceAccessSchema = `CREATE TABLE IF NOT EXISTS service_access(company_id text NOT NULL REFERENCES companies(id),user_id text NOT NULL REFERENCES users(id),service_id text NOT NULL,service_type text NOT NULL CHECK(service_type IN ('ai','api')),access text NOT NULL CHECK(access IN ('ro','rw')),PRIMARY KEY(company_id,user_id,service_id)); ALTER TABLE tokens ADD COLUMN IF NOT EXISTS service_id text NOT NULL DEFAULT '';`

func platformAdmin(who Obj) bool { return str(who["role"]) == "owner" || str(who["role"]) == "admin" }
func (a *App) grants(who Obj) []Obj {
	return a.rows("SELECT service_id,service_type,access FROM service_access WHERE company_id=$1 AND user_id=$2 ORDER BY service_id", who["company_id"], who["user_id"])
}
func (a *App) servicePermission(id string, write bool) bool {
	if a.principal == nil || platformAdmin(a.principal) {
		return true
	}
	for _, g := range a.grants(a.principal) {
		if str(g["service_id"]) == id && (!write || str(g["access"]) == "rw" && str(a.principal["role"]) != "viewer") {
			return true
		}
	}
	return false
}
func (a *App) rawRecords(ws, kind string) []Obj {
	p := a.principal
	a.principal = nil
	defer func() { a.principal = p }()
	return a.records(ws, kind)
}
func (a *App) resourceService(ws, kind string, m Obj) string {
	switch kind {
	case "services", "providers":
		return str(m["id"])
	case "pipelines":
		return str(m["provider_id"])
	case "routes":
		if str(m["target_kind"]) != "ai" {
			return str(m["service_id"])
		}
		for _, p := range a.rawRecords(ws, "pipelines") {
			if p["id"] == m["pipeline_id"] {
				return str(p["provider_id"])
			}
		}
	}
	return str(m["owner_service_id"])
}
func (a *App) resourceVisible(ws, kind string, m Obj) bool {
	if a.principal == nil || platformAdmin(a.principal) {
		return true
	}
	if id := a.resourceService(ws, kind, m); id != "" {
		return a.servicePermission(id, false)
	}
	// Shared configuration is readable only when referenced by an assigned service.
	for _, s := range append(a.rawRecords(ws, "services"), a.rawRecords(ws, "providers")...) {
		if !a.servicePermission(str(s["id"]), false) {
			continue
		}
		if kind == "flowpolicies" && s["flow_policy_id"] == m["id"] || kind == "upstreams" && s["upstream_id"] == m["id"] {
			return true
		}
	}
	for _, p := range a.rawRecords(ws, "pipelines") {
		if !a.servicePermission(str(p["provider_id"]), false) {
			continue
		}
		if kind == "prompts" && p["prompt_id"] == m["id"] {
			return true
		}
		if kind == "guardrails" {
			for _, id := range stringArray(p["guardrail_ids"]) {
				if id == m["id"] {
					return true
				}
			}
		}
	}
	for _, r := range a.rawRecords(ws, "routes") {
		if kind == "flowpolicies" && r["flow_policy_id"] == m["id"] && a.servicePermission(a.resourceService(ws, "routes", r), false) {
			return true
		}
	}
	return false
}
func (a *App) enforceServiceAccess(r *http.Request, b, who Obj) {
	a.principal = who
	if platformAdmin(who) {
		return
	}
	path := r.URL.Path
	ws := str(who["workspace"])
	write := r.Method != "GET" && r.Method != "HEAD"
	if path == "/api/auth/logout" || path == "/api/me" || path == "/api/company" && r.Method == "GET" || path == "/api/platform-tokens" || strings.HasPrefix(path, "/api/platform-tokens/") {
		return
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 2 {
		fail(403, "Service access required")
	}
	kind := parts[1]
	switch kind {
	case "services", "providers", "pipelines", "routes", "prompts", "guardrails", "flowpolicies", "upstreams", "extensions":
		if !write {
			return
		}
		if len(parts) > 3 && !(kind == "services" && len(parts) == 4 && parts[3] == "routes") {
			fail(403, "Only service-scoped resource mutations are allowed")
		}
		id := ""
		if len(parts) > 2 {
			id = parts[2]
		}
		candidate := b
		if id != "" {
			old := Obj{}
			for _, m := range a.rawRecords(ws, kind) {
				if str(m["id"]) == id {
					old = m
					break
				}
			}
			if old["id"] == nil {
				fail(404, "Resource not found")
			}
			if !a.servicePermission(a.resourceService(ws, kind, old), true) {
				fail(403, "Read/write access to this service is required")
			}
			candidate = mergeResource(old, b)
			candidate["id"] = id
		}
		if kind == "services" && len(parts) == 4 {
			if !a.servicePermission(id, true) {
				fail(403, "Read/write service access required")
			}
			return
		}
		if (kind == "services" || kind == "providers") && id == "" {
			fail(403, "Only platform administrators create services")
		}
		if !a.servicePermission(a.resourceService(ws, kind, candidate), true) {
			fail(403, "Assign this resource to a service with read/write access")
		}
		return
	case "events", "analytics", "openapi.json", "plugins", "keys":
		if !write {
			return
		}
		if kind == "keys" {
			id := str(b["service_id"])
			if r.Method == "DELETE" && len(parts) == 3 {
				id = str(a.first("SELECT service_id FROM tokens WHERE digest=$1 AND workspace=$2", parts[2], ws)["service_id"])
			}
			if id != "" && a.servicePermission(id, true) {
				return
			}
		}
		fail(403, "Service-scoped access required")
	case "api-playground":
		if a.servicePermission(str(b["service_id"]), true) {
			return
		}
		fail(403, "Read/write service access required to send requests")
	case "playground":
		for _, p := range a.rawRecords(ws, "pipelines") {
			if str(p["id"]) == fallback(b["model"],str(b["pipeline"])) || str(p["alias"]) == fallback(b["model"],str(b["pipeline"])) {
				if a.servicePermission(str(p["provider_id"]), true) {
					return
				}
			}
		}
		fail(403, "Read/write AI service access required")
	default:
		fail(403, "Platform administrator access required")
	}
}
func (a *App) serviceAccessAPI(r *http.Request, b, who Obj) (Obj, bool) {
	if r.URL.Path != "/api/service-access" {
		return nil, false
	}
	requireCompanyAdmin(who)
	company := str(who["company_id"])
	if r.Method == "GET" {
		return Obj{"data": Obj{"items": a.rows("SELECT user_id,service_id,service_type,access FROM service_access WHERE company_id=$1 ORDER BY user_id,service_id", company)}}, true
	}
	if r.Method != "PUT" {
		fail(405, "Use GET or PUT")
	}
	id := required(b["user_id"], "User", 100)
	member := a.first("SELECT role FROM company_members WHERE company_id=$1 AND user_id=$2 FOR UPDATE", company, id)
	if member["role"] == nil {
		fail(404, "User not found")
	}
	if member["role"] == "owner" {
		fail(409, "Owner access cannot be changed")
	}
	role := normalizedMemberRole(str(b["role"]))
	if role != "admin" && role != "developer" && role != "viewer" {
		fail(400, "Choose admin, developer or viewer")
	}
	checkMemberManagement(who,str(member["role"]),role)
	grants, ok := b["grants"].([]any)
	if !ok || len(grants) > 512 {
		fail(400, "Provide a grants array of at most 512 services")
	}
	seen := map[string]bool{}
	for _, raw := range grants {
		g := obj(raw)
		sid := str(g["service_id"])
		domain := str(g["service_type"])
		kind := "services"
		if domain == "ai" {
			kind = "providers"
		} else if domain != "api" {
			fail(400, "Choose API or AI service")
		}
		if a.record(str(who["workspace"]), kind, sid)["id"] == nil || seen[sid] {
			fail(400, "Invalid or duplicate service")
		}
		seen[sid] = true
		if g["access"] != "ro" && g["access"] != "rw" {
			fail(400, "Use ro or rw grants")
		}
	}
	a.exec("INSERT INTO workspace_members VALUES($1,$2) ON CONFLICT DO NOTHING",who["workspace"],id)
 a.exec("UPDATE company_members SET role=$1 WHERE company_id=$2 AND user_id=$3", role, company, id)
	a.exec("DELETE FROM service_access WHERE company_id=$1 AND user_id=$2", company, id)
	for _, raw := range grants {
		g := obj(raw)
		access := str(g["access"])
		if role == "viewer" {
			access = "ro"
		}
		a.exec("INSERT INTO service_access VALUES($1,$2,$3,$4,$5)", company, id, g["service_id"], g["service_type"], access)
	}
	a.exec("UPDATE tokens SET expires=LEAST(expires,$3),revoked_at=COALESCE(revoked_at,$3) WHERE user_id=$1 AND workspace=$2 AND kind='api'",id,who["workspace"],seconds())
	a.audit(str(who["workspace"]), "service_access.updated", id)
	return Obj{"data": Obj{"ok": true}}, true
}
func (a *App) snapshotToken(digest string) Obj {
	if a.snapshot == nil {
		return Obj{}
	}
	a.snapshot.prepare()
	return a.snapshot.tokenIndex[digest]
}
