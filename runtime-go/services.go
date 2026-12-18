package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func (a *App) serviceAPI(r *http.Request, b, who Obj) (Obj, bool) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 2 || parts[0] != "api" || (parts[1] != "services" && parts[1] != "routes" && parts[1] != "deployments") {
		return nil, false
	}
	kind := parts[1]
	ws := str(who["workspace"])
	if kind == "deployments" {
		if r.Method != "GET" {
			fail(405, "Use GET")
		}
		return Obj{"data": Obj{"mode": "automatic", "items": a.deploymentNodes(), "note": "Configuration changes publish automatically. Workers poll every 2 seconds; revocations propagate at sync. Leases expire after 15 minutes offline."}}, true
	}
	id := ""
	if len(parts) > 2 {
		id = parts[2]
	}
	parentService := ""
	if kind == "services" && len(parts) == 4 && parts[3] == "routes" {
		parentService = parts[2]
		if a.record(ws, "services", parentService)["id"] == nil {
			fail(404, "Service not found")
		}
		if r.Method != "GET" && r.Method != "POST" {
			fail(405, "Use GET or POST on service routes")
		}
		if supplied := str(b["service_id"]); supplied != "" && supplied != parentService {
			fail(400, "Route must belong to the selected service")
		}
		if str(b["target_kind"]) == "ai" {
			fail(400, "API service routes cannot target an AI config")
		}
		b["service_id"] = parentService
		b["target_kind"] = "http"
		kind = "routes"
		id = ""
	}
	if len(parts) > 3 && parentService == "" {
		fail(404, "Unknown resource")
	}
	if r.Method == "GET" {
		items := []Obj{}
		for _, m := range a.records(ws, kind) {
			if parentService != "" && str(m["service_id"]) != parentService {
				continue
			}
			items = append(items, public(m))
		}
		return Obj{"data": Obj{"items": items}}, true
	}
	old := Obj{}
	if id != "" {
		old = a.record(ws, kind, id)
		if old["id"] == nil {
			fail(404, "Resource not found")
		}
	}
	if r.Method == "DELETE" {
		if id == "" {
			fail(400, "Resource ID required")
		}
		if kind == "services" {
			for _, rt := range a.records(ws, "routes") {
				if str(rt["service_id"]) == id {
					fail(409, "Detach service from its routes first")
				}
			}
		}
		a.exec("DELETE FROM resources WHERE workspace=$1 AND kind=$2 AND id=$3", ws, kind, id)
		a.exec("DELETE FROM secrets WHERE workspace=$1 AND id=$2", ws, id)
		a.audit(ws, kind+".deleted", id)
		return Obj{"data": Obj{"ok": true}}, true
	}
	if r.Method != "POST" && r.Method != "PUT" {
		fail(405, "Use GET, POST, PUT or DELETE")
	}
	if r.Method == "PUT" && id == "" {
		fail(400, "Resource ID required")
	}
	if r.Method == "POST" && id != "" {
		fail(405, "Use PUT for an existing resource")
	}
	d := mergeResource(old, b)
	if id == "" {
		id = uid(kind[:3] + "_")
	}
	d["id"] = id
	d["name"] = required(d["name"], "Name", 200)
	if d["enabled"] == nil {
		d["enabled"] = true
	}
	if kind == "services" {
		a.validateExtensionRefs(ws, d["extension_refs"])
		a.validatePolicyRef(ws, d, "api")
		if pool := str(d["upstream_id"]); pool != "" && a.record(ws, "upstreams", pool)["id"] == nil {
			fail(400, "Choose an existing backend pool")
		}
		if flag(b["clear_upstream_key"]) {
			a.exec("DELETE FROM secrets WHERE workspace=$1 AND id=$2", ws, id)
			delete(d, "secret_ref")
			d["has_secret"] = false
		}
		delete(d, "clear_upstream_key")
		d["protocol"] = fallback(d["protocol"], "rest")
		if str(d["protocol"]) != "rest" {
			fail(400, "Only REST/HTTP is implemented; gRPC is planned")
		}
		if t := str(d["type"]); t != "http" && t != "rerank" {
			fail(400, "Service type must be http or rerank; use provider connections for LLM/embedding adapters")
		}
		validation := Obj{"base_url": d["base_url"], "adapter": "openai"}
		a.safeProvider(validation)
		d["base_url"] = validation["base_url"]
		if d["timeout_seconds"] == nil {
			d["timeout_seconds"] = 30
		}
		if n := num(d["timeout_seconds"]); n < 1 || n > 60 {
			fail(400, "Timeout must be 1–60 seconds")
		}
		if key := str(b["api_key"]); key != "" {
			cipher := a.first("SELECT encode(pgp_sym_encrypt($1,$2),'base64') AS value", key, a.master)["value"]
			a.exec("INSERT INTO secrets VALUES($1,$2,$3) ON CONFLICT(id) DO UPDATE SET ciphertext=EXCLUDED.ciphertext WHERE secrets.workspace=EXCLUDED.workspace", id, ws, cipher)
			d["secret_ref"] = id
			d["has_secret"] = true
		}
		delete(d, "api_key")
	} else {
		prefix := required(d["path"], "Path prefix", 200)
		if !strings.HasPrefix(prefix, "/") || strings.ContainsAny(prefix, "?#%\\") || strings.Contains(prefix, "..") || prefix == "/" {
			fail(400, "Use a path such as /crm without query, escape sequences or traversal")
		}
		d["path"] = strings.TrimRight(prefix, "/")
		method := strings.ToUpper(required(d["method"], "Method", 10))
		if method != "GET" && method != "HEAD" && method != "OPTIONS" && method != "POST" && method != "PUT" && method != "PATCH" && method != "DELETE" {
			fail(400, "Unsupported route method")
		}
		d["method"] = method
		host := strings.ToLower(strings.TrimSpace(str(d["host"])))
		if host != "" && !validFlowHost(host) {
			fail(400, "Use an exact gateway hostname without scheme, port or path")
		}
		d["host"] = host
		if strings.HasPrefix(str(d["path"]), "/_froth") || strings.HasPrefix(str(d["path"]), "/internal") {
			fail(400, "This path is reserved for gateway operations")
		}
		a.exec("SELECT pg_advisory_xact_lock(81118223)")
		for _, row := range a.rows("SELECT workspace,data FROM resources WHERE kind='routes'") {
			rt := Obj{}
			decodeJSON(str(row["data"]), &rt)
			if str(rt["id"]) == id || str(rt["host"]) != host || !flag(rt["enabled"]) || !flag(d["enabled"]) {
				continue
			}
			if str(rt["method"]) == method && pathsOverlap(str(rt["path"]), str(d["path"])) {
				fail(409, "This hostname, method and path is already assigned to an enabled route")
			}
		}
		if str(d["target_kind"]) == "ai" {
			p := a.record(ws, "pipelines", str(d["pipeline_id"]))
			if p["id"] == nil {
				fail(400, "Choose an existing AI config")
			}
			if method != "POST" {
				fail(400, "AI routes require POST")
			}
			d["service_id"] = ""
		} else {
			d["target_kind"] = "http"
			if a.record(ws, "services", str(d["service_id"]))["id"] == nil {
				fail(400, "Choose an existing service")
			}
			d["pipeline_id"] = ""
		}
		policyID := str(d["flow_policy_id"])
		d["policy_mode"] = "inherit"
		if policyID != "" {
			d["policy_mode"] = "override"
			policy := a.record(ws, "flowpolicies", policyID)
			if domain := str(policy["domain"]); domain != "" && domain != map[bool]string{true: "ai", false: "api"}[str(d["target_kind"]) == "ai"] {
				fail(400, "AI and API policies cannot be mixed")
			}
			if policy["id"] == nil {
				fail(400, "Choose a Flow Policy in this workspace")
			}
			version := num(d["flow_policy_version"])
			if fmtVersion := fmt.Sprint(d["flow_policy_version"]); fmtVersion != strconv.Itoa(version) {
				fail(400, "Policy version must be a whole number")
			}
			valid := false
			for _, v := range arr(policy["versions"]) {
				if num(obj(v)["version"]) == version {
					valid = true
				}
			}
			if !valid {
				fail(400, "Choose an existing Flow Policy version")
			}
		}
		if policyID == "" {
			d["flow_policy_id"] = ""
			d["flow_policy_version"] = 0
		}
		for _, rt := range a.records(ws, "routes") {
			if str(rt["id"]) != id && str(rt["host"]) == host && str(rt["method"]) == method && (str(rt["path"]) == str(d["path"]) || strings.HasPrefix(str(rt["path"]), str(d["path"])+"/") || strings.HasPrefix(str(d["path"]), str(rt["path"])+"/")) {
				fail(409, "Route overlaps an existing method/path matcher")
			}
		}
	}
	d["revision"] = num(old["revision"]) + 1
	a.save(ws, kind, d)
	a.audit(ws, kind+".saved", id)
	status := 201
	if r.Method == "PUT" {
		status = 200
	}
	return Obj{"status": status, "data": public(d)}, true
}
func stripHop(h http.Header) {
	for _, v := range strings.Split(h.Get("Connection"), ",") {
		h.Del(strings.TrimSpace(v))
	}
	for _, k := range []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade"} {
		h.Del(k)
	}
}
func (a *App) proxyHTTP(w http.ResponseWriter, r *http.Request) {
	if a.snapshot == nil {
		fail(404, "Use the data-plane endpoint")
	}
	ws, path, who := a.routeScope(r)
	for _, part := range strings.Split(path, "/") {
		if part == "." || part == ".." || strings.Contains(part, "\\") {
			fail(400, "Ambiguous path segments are not accepted")
		}
	}
	candidates := []Obj{}
	for _, rt := range a.records(ws, "routes") {
		candidates = append(candidates, Obj{"workspace": ws, "data": rt})
	}
	route := obj(selectMatchingRoute(candidates, requestFlowHost(r), r.Method, path, r.Header.Get("X-Froth-Ingress") == "direct")["data"])
	if route["id"] == nil {
		fail(404, "No enabled route matches this method/path")
	}
	a.serviceDomain = map[bool]string{true: "ai", false: "api"}[str(route["target_kind"]) == "ai"]
	if a.worker != nil && a.worker.domain != "" && a.worker.domain != "shared" && a.worker.domain != a.serviceDomain {
		fail(403, "This worker cannot serve the other service domain")
	}

	policy, who := a.checkedRoutePolicy(w, r, ws, route, who)
	transformRequest(r, policy)
	policySteps := []Obj{{"stage": "Flow Policy", "check": str(route["flow_policy_id"]), "version": route["flow_policy_version"], "outcome": "allowed", "access": policy["access"]}}
	a.flowTrail = policySteps
	applyFlowHeaders(w.Header(), policy["response_headers"])
	if str(route["target_kind"]) == "ai" {
		b := Obj{}
		b = decodeObject(w, r, 256*1024)
		p := a.record(ws, "pipelines", str(route["pipeline_id"]))
		if p["id"] == nil {
			fail(503, "Configured AI target is unavailable")
		}
		b["model"] = p["alias"]
		delete(b, "pipeline")
		if flag(b["stream"]) {
			fail(400, "Use /v1/chat/completions for buffered SSE")
		}
		out := a.infer(r.Context(), ws, b, "chat", a.node, str(who["digest"]))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(num(out["status"]))
		_ = json.NewEncoder(w).Encode(out["data"])
		return
	}
	service := a.record(ws, "services", str(route["service_id"]))
	if !flag(service["enabled"]) {
		fail(503, "Upstream service disabled")
	}
	// Validate the URL shape; destination hosts and IPs remain unrestricted.
	backendURL, backendPool := a.serviceBackend(ws, service)
	validation := Obj{"base_url": backendURL, "adapter": "openai"}
	a.safeProvider(validation)
	target, e := url.Parse(backendURL)
	if e != nil {
		fail(502, "Invalid upstream")
	}
	baseEscaped := strings.TrimRight(target.EscapedPath(), "/")
	suffixEscaped := r.URL.EscapedPath()
	if r.Header.Get("X-Froth-Ingress") != "direct" {
		suffixEscaped = strings.TrimPrefix(suffixEscaped, "/proxy")
	}
	suffix := path
	if flag(route["strip_prefix"]) {
		suffix = strings.TrimPrefix(path, str(route["path"]))
		suffixEscaped = strings.TrimPrefix(suffixEscaped, str(route["path"]))
	}
	target.Path = strings.TrimRight(target.Path, "/") + "/" + strings.TrimLeft(suffix, "/")
	target.RawPath = baseEscaped + "/" + strings.TrimLeft(suffixEscaped, "/")
	target.RawQuery = r.URL.RawQuery
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(num(service["timeout_seconds"]))*time.Second)
	defer cancel()
	raw, e := io.ReadAll(io.LimitReader(r.Body, 256*1024+1))
	if e != nil || len(raw) > 256*1024 {
		fail(413, "Request body exceeds 256 KiB")
	}
	req, e := http.NewRequestWithContext(ctx, r.Method, target.String(), strings.NewReader(string(raw)))
	if e != nil {
		fail(400, "Invalid request")
	}
	req.Header = r.Header.Clone()
	if len(obj(policy["response_body"])) > 0 {
		req.Header.Set("Accept-Encoding", "identity")
	}
	a.runAPIExtensions(ctx, ws, service, req)
	applyFlowHeaders(req.Header, policy["request_headers"])
	stripHop(req.Header)
	for _, k := range []string{"Cookie", "X-API-Key", "X-Workspace-ID", "X-Node-Token", "X-Node-ID", "X-Plac-Node", "Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Froth-Ingress", "X-Real-IP"} {
		req.Header.Del(k)
	}
	// Preserve backend bearer credentials on public routes; consume only gateway keys.
	if str(policy["access"]) == "api_key" || str(obj(policy["auth"])["mode"]) != "" && str(obj(policy["auth"])["mode"]) != "none" {
		req.Header.Del("Authorization")
	} else if a.snapshot != nil {
		a.snapshot.prepare()
		if a.snapshot.tokenIndex[hash(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))] != nil {
			req.Header.Del("Authorization")
		}
	}
	for _, cookie := range r.Cookies() {
		if cookie.Name != "frothai_ai_session" {
			req.AddCookie(cookie)
		}
	}
	if key := a.credential(ws, str(service["secret_ref"])); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	start := time.Now()
	trace := uid("trace_")
	resp, e := a.client.Do(req)
	a.observeBackend(ws, backendPool, backendURL, e != nil || resp != nil && resp.StatusCode >= 500)
	status := 502
	event := Obj{"id": uid("req_"), "trace_id": trace, "node": a.node, "route": route["name"], "pipeline": route["name"], "provider": service["name"], "operation": "http", "service_id": service["id"], "upstream_id": backendPool["id"], "backend_target": backendURL, "revision": route["revision"], "request_method": r.Method, "request_path": shortRequestPath(r), "request_host": requestFlowHost(r), "timeout_seconds": service["timeout_seconds"], "cost_status": "not_applicable", "usage_known": false, "timeline": []Obj{{"stage": "route", "outcome": "matched"}}, "spans": []Obj{}}
	w.Header().Set("X-Froth-Trace-ID", trace)
	w.Header().Set("X-Froth-Request-ID", str(event["id"]))
	defer func() {
		event["status"] = status
		event["duration_ms"] = float64(time.Since(start).Microseconds()) / 1000
		event["spans"] = []Obj{{"name": "HTTP upstream", "offset_ms": 0, "duration_ms": event["duration_ms"], "outcome": map[bool]string{true: "error", false: "completed"}[status >= 500]}}
		a.event(ws, event)
	}()
	if e != nil {
		code, message := upstreamDiagnostic(e, num(service["timeout_seconds"]))
		event["error_code"] = code
		event["error_message"] = message
		event["failure_stage"] = "upstream request"
		panic(fault{code: 502, message: message, traceID: trace, requestID: str(event["id"])})
	}
	event["upstream_status"] = resp.StatusCode
	if resp.StatusCode >= 400 {
		event["error_code"] = "UPSTREAM_HTTP_ERROR"
		event["error_message"] = "Backend returned HTTP " + strconv.Itoa(resp.StatusCode)
		event["failure_stage"] = "backend response"
	}
	defer resp.Body.Close()
	body, e := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024+1))
	if e != nil || len(body) > 8*1024*1024 {
		event["error_code"] = "UPSTREAM_BODY_ERROR"
		event["error_message"] = "Backend response could not be read completely or exceeded the 8 MiB limit"
		event["failure_stage"] = "response body"
		fail(502, str(event["error_message"]))
	}
	if len(obj(policy["response_body"])) > 0 {
		body = transformJSON(body, obj(policy["response_body"]), resp.Header.Get("Content-Type"), resp.Header.Get("Content-Encoding"))
		for _, h := range []string{"Content-Length", "ETag", "Content-MD5", "Digest"} {
			resp.Header.Del(h)
		}
	}
	if len(obj(policy["response_query"])) > 0 && resp.Header.Get("Location") != "" {
		location, e := url.Parse(resp.Header.Get("Location"))
		if e != nil {
			fail(502, "Invalid redirect URL from backend")
		}
		transformQuery(location, obj(policy["response_query"]))
		resp.Header.Set("Location", location.String())
	}
	stripHop(resp.Header)
	for k, values := range resp.Header {
		if strings.EqualFold(k, "Set-Cookie") || strings.HasPrefix(strings.ToLower(k), "x-node-") {
			continue
		}
		for _, v := range values {
			w.Header().Add(k, v)
		}
	}
	applyFlowHeaders(w.Header(), policy["response_headers"])
	status = resp.StatusCode
	w.Header().Set("X-Froth-Trace-ID", trace)
	w.Header().Set("X-Plac-Trace-ID", trace)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (a *App) deploymentNodes() []Obj {
	nodes := []Obj{}
	for _, n := range a.visibleNodes() {
		if flag(n["enabled"]) {
			nodes = append(nodes, Obj{"id": n["id"], "revision": n["revision"], "heartbeat": n["heartbeat"], "telemetry_pending": n["telemetry_pending"]})
		}
	}
	return nodes
}
