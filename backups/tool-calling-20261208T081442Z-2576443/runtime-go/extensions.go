package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

func (a *App) extensionAPI(r *http.Request, b, who Obj) (Obj, bool) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 2 || parts[0] != "api" || parts[1] != "extensions" {
		return nil, false
	}
	if len(parts) > 3 {
		fail(404, "Unknown extension endpoint")
	}
	ws := str(who["workspace"])
	if r.Method == "GET" {
		items := []Obj{}
		for _, e := range a.records(ws, "extensions") {
			items = append(items, public(e))
		}
		return Obj{"data": Obj{"items": items}}, true
	}
	requireCompanyAdmin(who)
	if r.Method == "DELETE" && len(parts) == 3 {
		for _, s := range a.records(ws, "services") {
			for _, ref := range arr(s["extension_refs"]) {
				if str(obj(ref)["id"]) == parts[2] {
					fail(409, "Detach extension from services first")
				}
			}
		}
		a.exec("DELETE FROM resources WHERE workspace=$1 AND kind='extensions' AND id=$2", ws, parts[2])
		a.exec("DELETE FROM secrets WHERE workspace=$1 AND id=$2", ws, parts[2])
		a.audit(ws, "extension.deleted", parts[2])
		return Obj{"data": Obj{"ok": true}}, true
	}
	if r.Method != "POST" || len(parts) != 2 {
		fail(405, "Published packages are immutable; POST a new version")
	}
	name := required(b["name"], "Extension name", 100)
	version := required(b["version"], "Package version", 40)
	language := str(b["runtime"])
	if language != "go" && language != "python" {
		fail(400, "Runtime must be go or python")
	}
	for _, e := range a.records(ws, "extensions") {
		if str(e["name"]) == name && str(e["version"]) == version {
			fail(409, "This package version is already registered")
		}
	}
	validation := Obj{"base_url": b["endpoint"], "adapter": "openai"}
	a.safeProvider(validation)
	schema := obj(b["configuration"])
	if len(schema) > 12 {
		fail(400, "Use at most 12 configuration fields")
	}
	for key, v := range schema {
		if !headerName.MatchString(key) || len(key) > 60 {
			fail(400, "Invalid configuration field")
		}
		switch str(v) {
		case "string", "number", "boolean":
		default:
			fail(400, "Fields support string, number or boolean")
		}
	}
	readAuth := false
	if v, exists := b["read_authorization"]; exists {
		var valid bool
		readAuth, valid = v.(bool)
		if !valid {
			fail(400, "read_authorization must be boolean")
		}
	}
	id := uid("ext_")
	e := Obj{"id": id, "name": name, "version": version, "runtime": language, "domain": "api", "endpoint": validation["base_url"], "configuration": schema, "read_authorization": readAuth, "stage": "request", "contract": "froth.extension.v1", "timeout_ms": 1000}
	if key := str(b["runner_key"]); key != "" {
		cipher := a.first("SELECT encode(pgp_sym_encrypt($1,$2),'base64') AS value", key, a.master)["value"]
		a.exec("INSERT INTO secrets VALUES($1,$2,$3)", id, ws, cipher)
		e["secret_ref"] = id
		e["has_secret"] = true
	}
	a.save(ws, "extensions", e)
	a.audit(ws, "extension.registered", id)
	return Obj{"status": 201, "data": public(e)}, true
}
func (a *App) validateExtensionRefs(ws string, value any) {
	if value == nil {
		return
	}
	refs, valid := value.([]any)
	if !valid || len(refs) > 4 {
		fail(400, "Use at most four extension attachments")
	}
	seen := map[string]bool{}
	for _, raw := range refs {
		ref := obj(raw)
		id := str(ref["id"])
		if seen[id] {
			fail(400, "Duplicate extension attachment")
		}
		seen[id] = true
		e := a.record(ws, "extensions", id)
		if e["id"] == nil {
			fail(400, "Choose a registered API extension")
		}
		config := obj(ref["config"])
		schema := obj(e["configuration"])
		for k, v := range config {
			switch str(schema[k]) {
			case "string":
				if _, ok := v.(string); !ok || len(str(v)) > 2048 {
					fail(400, "Invalid text setting")
				}
			case "number":
				if _, ok := v.(float64); !ok {
					fail(400, "Invalid numeric setting")
				}
			case "boolean":
				if _, ok := v.(bool); !ok {
					fail(400, "Invalid boolean setting")
				}
			default:
				fail(400, "Unknown extension setting")
			}
		}
	}
}
func (a *App) runAPIExtensions(ctx context.Context, ws string, service Obj, request *http.Request) {
	if a.worker != nil && len(arr(service["extension_refs"])) > 0 {
		a.brokerExtensionRequest(ctx, ws, service, request)
		return
	}
	start := time.Now()
	defer func() {
		if value := recover(); value != nil {
			code := 503
			if f, ok := value.(fault); ok {
				code = f.code
			}
			id, trace := uid("req_"), uid("trace_")
			a.event(ws, Obj{"id": id, "trace_id": trace, "service_id": service["id"], "provider": service["name"], "operation": "api_extension", "node": a.node, "status": code, "duration_ms": float64(time.Since(start).Microseconds()) / 1000, "usage_known": false, "cost_status": "not_applicable", "timeline": []any{Obj{"stage": "API extension", "outcome": "blocked"}}})
			if f, ok := value.(fault); ok {
				f.traceID = trace
				f.requestID = id
				panic(f)
			}
			panic(value)
		}
	}()

	for _, raw := range arr(service["extension_refs"]) {
		ref := obj(raw)
		e := a.record(ws, "extensions", str(ref["id"]))
		if e["id"] == nil {
			fail(503, "Pinned API extension unavailable")
		}
		headers := Obj{}
		for k, v := range request.Header {
			low := strings.ToLower(k)
			if low == "cookie" || low == "authorization" && !flag(e["read_authorization"]) || strings.HasPrefix(low, "x-node-") || strings.HasPrefix(low, "x-froth-") || strings.HasPrefix(low, "x-plac-") {
				continue
			}
			headers[k] = strings.Join(v, ", ")
		}
		callCtx, cancel := context.WithTimeout(ctx, time.Second)
		call, err := http.NewRequestWithContext(callCtx, "POST", str(e["endpoint"]), strings.NewReader(jsonstr(Obj{"contract": "froth.extension.v1", "package": e["name"], "version": e["version"], "config": ref["config"], "request": Obj{"method": request.Method, "path": request.URL.Path, "headers": headers}})))
		if err != nil {
			cancel()
			fail(503, "Invalid extension endpoint")
		}
		call.Header.Set("Content-Type", "application/json")
		if key := a.credential(ws, str(e["secret_ref"])); key != "" {
			call.Header.Set("Authorization", "Bearer "+key)
		}
		response, err := a.client.Do(call)
		if err != nil {
			cancel()
			fail(503, "API extension unavailable; request was not forwarded")
		}
		out := Obj{}
		decodeErr := json.NewDecoder(io.LimitReader(response.Body, 32768)).Decode(&out)
		response.Body.Close()
		cancel()
		allowed, valid := out["allow"].(bool)
		if response.StatusCode != 200 || decodeErr != nil || !valid {
			fail(503, "API extension returned an invalid decision")
		}
		if !allowed {
			status := num(out["status"])
			if status != 401 && status != 403 {
				status = 403
			}
			fail(status, "API extension denied this request")
		}
		a.flowTrail = append(a.flowTrail, Obj{"stage": "API extension", "check": e["name"], "version": e["version"], "outcome": "allowed"})
		if out["request_headers"] != nil {
			config := flowConfig(Obj{"access": "public", "request_headers": out["request_headers"]})
			applyFlowHeaders(request.Header, config["request_headers"])
		}
	}
}
