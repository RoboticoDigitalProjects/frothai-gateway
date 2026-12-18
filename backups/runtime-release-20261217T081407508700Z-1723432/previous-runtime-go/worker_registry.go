package main

import (
	"net/http"
	"os"
	"strings"
)

func (a *App) workerRegistration(id string) Obj {
	if a.db == nil {
		return Obj{}
	}
	return a.record(a.companyScope(), "worker_registry", id)
}
func (a *App) workerToken(id string) string {
	reg := a.workerRegistration(id)
	if reg["id"] != nil {
		if !flag(reg["enabled"]) {
			return ""
		}
		return a.credential(a.companyScope(), str(reg["secret_ref"]))
	}
	return a.nodeTokens[id]
}
func (a *App) workerKnown(id string) bool {
	return a.nodeTokens[id] != "" || a.workerRegistration(id)["id"] != nil
}
func (a *App) workerDomain(id string) string {
	if a.workerRegistration(id)["id"] != nil {
		if aiOnly() {
			return "ai"
		}
		return "shared"
	}
	return nodeDomain(id)
}
func (a *App) workerEndpoint(id string) string {
	if reg := a.workerRegistration(id); reg["id"] != nil {
		return str(reg["url"])
	}
	for _, v := range strings.Split(os.Getenv("NODE_URLS"), ",") {
		p := strings.SplitN(v, "=", 2)
		if len(p) == 2 && p[0] == id {
			return p[1]
		}
	}
	return "https://" + id + ":8080"
}
func (a *App) workersAPI(r *http.Request, b, who Obj) (Obj, bool) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 2 || parts[0] != "api" || parts[1] != "workers" {
		return nil, false
	}
	if len(parts) > 3 {
		fail(404, "Unknown worker endpoint")
	}
	if r.Method == "GET" {
		items := []Obj{}
		seen := map[string]bool{}
		for _, n := range a.visibleNodes() {
			id := str(n["id"])
			seen[id] = true
			items = append(items, Obj{"id": id, "url": n["url"], "enabled": n["enabled"], "healthy": flag(n["enabled"]) && int64(num(n["heartbeat"])) > seconds()-workerHeartbeatWindowSeconds, "heartbeat": n["heartbeat"], "revision": n["revision"], "service_domain": a.workerDomain(id)})
		}
		for _, reg := range a.records(str(who["workspace"]), "worker_registry") {
			if !seen[str(reg["id"])] {
				items = append(items, Obj{"id": reg["id"], "url": reg["url"], "enabled": reg["enabled"], "healthy": false, "service_domain": registeredWorkerDomain()})
			}
		}
		return Obj{"data": Obj{"items": items}}, true
	}
	requireCompanyAdmin(who)
	ws := str(who["workspace"])
	if r.Method == "POST" && len(parts) == 2 {
		id := required(b["id"], "Worker ID", 63)
		if !validFlowHost(id) || strings.Contains(id, ".") {
			fail(400, "Use a worker name containing letters, numbers or hyphens")
		}
		if a.workerKnown(id) {
			fail(409, "Worker ID already registered")
		}
		url := Obj{"base_url": b["url"], "adapter": "openai"}
		a.safeProvider(url)
		if !strings.HasPrefix(str(url["base_url"]), "https://") {
			fail(400, "Worker endpoints must use verified HTTPS")
		}
		token := uid("froth_node_")
		cipher := a.first("SELECT encode(pgp_sym_encrypt($1,$2),'base64') AS value", token, a.master)["value"]
		a.exec("INSERT INTO secrets VALUES($1,$2,$3)", id, ws, cipher)
		a.save(ws, "worker_registry", Obj{"id": id, "url": url["base_url"], "enabled": true, "secret_ref": id})
		a.audit(ws, "worker.registered", id)
		return Obj{"status": 201, "data": Obj{"id": id, "url": url["base_url"], "node_token": token, "domain": registeredWorkerDomain(), "note": "Shown once. Start a worker with this identity, a trusted TLS certificate and its own state volume. Registration does not create a VM/container or modify your external load balancer."}}, true
	}
	if r.Method == "PUT" && len(parts) == 3 {
		id := parts[2]
		if !a.workerKnown(id) {
			fail(404, "Worker not found")
		}
		enabled, ok := b["enabled"].(bool)
		if !ok {
			fail(400, "enabled must be boolean")
		}
		reg := a.workerRegistration(id)
		if reg["id"] != nil {
			reg["enabled"] = enabled
			a.save(ws, "worker_registry", reg)
		}
		a.exec("UPDATE nodes SET enabled=$1 WHERE id=$2", enabled, id)
		a.audit(ws, "worker.updated", id)
		return Obj{"data": Obj{"ok": true, "note": "Disabled workers cannot refresh their lease. Remove them from the external load balancer; an existing offline lease lasts up to 15 minutes."}}, true
	}
	fail(405, "Use GET, POST or PUT")
	return nil, true
}

func registeredWorkerDomain() string {
	if aiOnly() {
		return "ai"
	}
	return "shared"
}
