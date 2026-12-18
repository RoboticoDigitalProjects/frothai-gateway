package main

import (
	"net/http"
	"strings"
	"time"
)

func (a *App) validatePolicyRef(ws string, d Obj, domain string) {
	id := str(d["flow_policy_id"])
	if id == "" {
		d["flow_policy_version"] = 0
		return
	}
	p := a.record(ws, "flowpolicies", id)
	if p["id"] == nil || fallback(p["domain"], "api") != domain {
		fail(400, "Choose a policy for this service type")
	}
	for _, v := range arr(p["versions"]) {
		if num(obj(v)["version"]) == num(d["flow_policy_version"]) && num(d["flow_policy_version"]) > 0 {
			return
		}
	}
	fail(400, "Choose an existing policy version")
}
func (a *App) upstreamsAPI(r *http.Request, b, who Obj) (Obj, bool) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 2 || parts[0] != "api" || parts[1] != "upstreams" {
		return nil, false
	}
	if len(parts) > 3 {
		fail(404, "Unknown backend pool endpoint")
	}
	ws := str(who["workspace"])
	id := ""
	if len(parts) == 3 {
		id = parts[2]
	}
	if r.Method == "GET" {
		items := []Obj{}
		for _, m := range a.records(ws, "upstreams") {
			if id == "" || str(m["id"]) == id {
				items = append(items, public(m))
			}
		}
		return Obj{"data": Obj{"items": items}}, true
	}
	if r.Method == "DELETE" {
		if id == "" {
			fail(400, "Pool ID required")
		}
		for _, s := range a.records(ws, "services") {
			if str(s["upstream_id"]) == id {
				fail(409, "Detach the pool from its services first")
			}
		}
		a.exec("DELETE FROM resources WHERE workspace=$1 AND kind='upstreams' AND id=$2", ws, id)
		a.audit(ws, "upstream.deleted", id)
		return Obj{"data": Obj{"ok": true}}, true
	}
	if r.Method != "POST" && r.Method != "PUT" {
		fail(405, "Use GET, POST, PUT or DELETE")
	}
	old := Obj{}
	if r.Method == "PUT" {
		old = a.record(ws, "upstreams", id)
		if id == "" || old["id"] == nil {
			fail(404, "Backend pool not found")
		}
	} else if id != "" {
		fail(405, "Use PUT for an existing pool")
	}
	d := mergeResource(old, b)
	d["name"] = required(d["name"], "Pool name", 200)
	d["algorithm"] = fallback(d["algorithm"], "weighted_round_robin")
	if d["algorithm"] != "weighted_round_robin" {
		fail(400, "Supported algorithm: weighted_round_robin")
	}
	targets, ok := d["targets"].([]any)
	if !ok || len(targets) < 1 || len(targets) > 32 {
		fail(400, "Configure 1–32 backend targets")
	}
	clean := []any{}
	seen := map[string]bool{}
	enabled := 0
	for _, v := range targets {
		t := obj(v)
		url := Obj{"base_url": t["url"], "adapter": "openai"}
		a.safeProvider(url)
		address := str(url["base_url"])
		if seen[address] {
			fail(400, "Backend target URLs must be unique")
		}
		seen[address] = true
		weight := num(t["weight"])
		if weight < 1 || weight > 100 || str(t["weight"]) != str(weight) {
			fail(400, "Target weights must be whole numbers from 1 to 100")
		}
		on := true
		if x, exists := t["enabled"]; exists {
			var valid bool
			on, valid = x.(bool)
			if !valid {
				fail(400, "Target enabled must be boolean")
			}
		}
		if on {
			enabled++
		}
		clean = append(clean, Obj{"url": address, "weight": weight, "enabled": on})
	}
	if enabled == 0 {
		fail(400, "Enable at least one backend target")
	}
	d["targets"] = clean
	if d["failure_threshold"] == nil {
		d["failure_threshold"] = 2
	}
	if d["cooldown_seconds"] == nil {
		d["cooldown_seconds"] = 15
	}
	if num(d["failure_threshold"]) < 1 || num(d["failure_threshold"]) > 20 || num(d["cooldown_seconds"]) < 1 || num(d["cooldown_seconds"]) > 300 {
		fail(400, "Use failure threshold 1–20 and cooldown 1–300 seconds")
	}
	if id == "" {
		if len(a.records(ws, "upstreams")) >= 512 {
			fail(409, "Backend pool capacity reached")
		}
		id = uid("ups_")
	}
	d["id"] = id
	d["revision"] = num(old["revision"]) + 1
	a.save(ws, "upstreams", d)
	a.audit(ws, "upstream.saved", id)
	status := 200
	if r.Method == "POST" {
		status = 201
	}
	return Obj{"status": status, "data": public(d)}, true
}

type backendHealth struct {
	failures int
	until    int64
}
type backendPoolState struct {
	revision string
	cursor   int
	health   map[string]backendHealth
	used     int64
}

func (a *App) poolState(ws string, pool Obj) *backendPoolState {
	w := a.worker
	if w.backendPools == nil {
		w.backendPools = map[string]*backendPoolState{}
	}
	key := ws + ":" + str(pool["id"])
	state := w.backendPools[key]
	revision := hash(jsonstr(pool))
	if state == nil || state.revision != revision {
		if state == nil && len(w.backendPools) >= 1024 {
			for k, v := range w.backendPools {
				if seconds()-v.used > 3600 {
					delete(w.backendPools, k)
				}
			}
			if len(w.backendPools) >= 1024 {
				fail(503, "Worker backend pool capacity reached")
			}
		}
		state = &backendPoolState{revision: revision, health: map[string]backendHealth{}}
		w.backendPools[key] = state
	}
	state.used = seconds()
	return state
}
func (a *App) serviceBackend(ws string, service Obj) (string, Obj) {
	id := str(service["upstream_id"])
	if id == "" {
		return str(service["base_url"]), Obj{}
	}
	pool := a.record(ws, "upstreams", id)
	if pool["id"] == nil {
		fail(503, "Configured backend pool unavailable")
	}
	if a.worker == nil {
		fail(503, "Backend selection requires a worker")
	}
	a.worker.mu.Lock()
	defer a.worker.mu.Unlock()
	state := a.poolState(ws, pool)
	total := 0
	eligible := []Obj{}
	for _, raw := range arr(pool["targets"]) {
		t := obj(raw)
		if flag(t["enabled"]) && state.health[str(t["url"])].until <= time.Now().Unix() {
			eligible = append(eligible, t)
			total += num(t["weight"])
		}
	}
	if total == 0 {
		fail(503, "No healthy backend targets; waiting for cooldown")
	}
	slot := state.cursor % total
	state.cursor = (state.cursor + 1) % total
	for _, t := range eligible {
		slot -= num(t["weight"])
		if slot < 0 {
			return str(t["url"]), pool
		}
	}
	fail(503, "Invalid backend weights")
	return "", nil
}
func (a *App) observeBackend(ws string, pool Obj, address string, failed bool) {
	if pool["id"] == nil || a.worker == nil {
		return
	}
	a.worker.mu.Lock()
	defer a.worker.mu.Unlock()
	state := a.poolState(ws, pool)
	health := state.health[address]
	if !failed {
		health = backendHealth{}
	} else {
		health.failures++
		if health.failures >= num(pool["failure_threshold"]) {
			health.until = seconds() + int64(num(pool["cooldown_seconds"]))
			health.failures = 0
		}
	}
	state.health[address] = health
}
