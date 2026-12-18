package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"
)

func (a *App) apiPlaygroundAPI(r *http.Request, b, who Obj) (Obj, bool) {
	if r.URL.Path != "/api/api-playground" {
		return nil, false
	}
	if r.Method != "POST" {
		fail(405, "Use POST")
	}
	nodes := a.visibleNodes()
	for _, n := range nodes {
		id := str(n["id"])
		if (a.workerDomain(id) != "api" && a.workerDomain(id) != "shared") || !flag(n["enabled"]) || int64(num(n["heartbeat"])) < seconds()-30 {
			continue
		}
		request, e := http.NewRequestWithContext(r.Context(), "POST", str(n["url"])+"/internal/api-test", strings.NewReader(jsonstr(Obj{"workspace": who["workspace"], "request": b})))
		if e != nil {
			panic(e)
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Node-Token", a.workerToken(id))
		resp, e := a.client.Do(request)
		if e != nil {
			fail(503, "API worker unavailable; request was not replayed")
		}
		defer resp.Body.Close()
		var out Obj
		if json.NewDecoder(io.LimitReader(resp.Body, 2*1024*1024)).Decode(&out) != nil {
			fail(502, "Invalid worker response")
		}
		return Obj{"status": resp.StatusCode, "data": out}, true
	}
	fail(503, "No healthy API worker")
	return nil, true
}
func (a *App) performAPITest(ctx context.Context, ws string, b Obj) Obj {
	if a.worker == nil || (a.worker.domain != "api" && a.worker.domain != "shared") {
		fail(403, "API Playground requires an API worker")
	}
	service := a.record(ws, "services", str(b["service_id"]))
	if service["id"] == nil || !flag(service["enabled"]) {
		fail(400, "Choose an enabled API service")
	}
	if str(service["protocol"]) == "grpc" {
		fail(400, "gRPC transport is not implemented yet")
	}
	backendURL := str(service["base_url"])
	pool := Obj{}
	if str(b["target"]) != "gateway" {
		backendURL, pool = a.serviceBackend(ws, service)
	}
	target, e := url.Parse(backendURL)
	if e != nil {
		fail(400, "Invalid service URL")
	}
	start := time.Now()
	a.serviceDomain = "api"
	if str(b["action"]) == "connect" {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		port := target.Port()
		if port == "" {
			port = "80"
			if target.Scheme == "https" {
				port = "443"
			}
		}
		tcp, e := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(target.Hostname(), port))
		result := Obj{"connected": e == nil, "transport": "TCP", "node": a.node, "duration_ms": float64(time.Since(start).Microseconds()) / 1000}
		if e != nil {
			result["error"] = "TCP connection failed"
			return result
		}
		defer tcp.Close()
		if target.Scheme == "https" {
			config, e := gatewayTLSConfig()
			if e != nil {
				panic(e)
			}
			config.ServerName = target.Hostname()
			conn := tls.Client(tcp, config)
			if e = conn.HandshakeContext(ctx); e != nil {
				result["connected"] = false
				result["error"] = "TLS certificate verification or handshake failed"
			} else {
				result["transport"] = "TLS · certificate verified"
			}
		}
		result["duration_ms"] = float64(time.Since(start).Microseconds()) / 1000
		return result
	}
	method := str(b["method"])
	switch method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
	default:
		fail(400, "Unsupported HTTP method")
	}
	path := str(b["path"])
	u, e := url.ParseRequestURI(path)
	if e != nil || !strings.HasPrefix(path, "/") || u.Host != "" || strings.HasPrefix(path, "//") || strings.Contains(path, "\\") {
		fail(400, "Use a relative API path beginning with /")
	}
	for _, segment := range strings.Split(u.Path, "/") {
		if segment == "." || segment == ".." {
			fail(400, "Ambiguous API path")
		}
	}
	payload := str(b["body"])
	if len(payload) > 256*1024 {
		fail(413, "Body exceeds 256 KiB")
	}
	headers := http.Header{}
	for k, v := range obj(b["headers"]) {
		if !headerName.MatchString(k) || strings.ContainsAny(str(v), "\r\n\x00") {
			fail(400, "Invalid request header")
		}
		headers.Set(k, str(v))
	}
	stripHop(headers)
	var status int
	var body []byte
	var responseHeaders http.Header
	if str(b["target"]) == "gateway" {
		route := a.record(ws, "routes", str(b["route_id"]))
		if route["id"] == nil || str(route["service_id"]) != str(service["id"]) || str(route["target_kind"]) == "ai" {
			fail(400, "Choose an API route for this service")
		}
		if method != str(route["method"]) || !(u.Path == str(route["path"]) || strings.HasPrefix(u.Path, str(route["path"])+"/")) {
			fail(400, "Request method/path must match the selected route")
		}
		request, e := http.NewRequestWithContext(ctx, method, "https://"+fallback(route["host"], "localhost")+path, bytes.NewBufferString(payload))
		if e != nil {
			fail(400, "Invalid request")
		}
		request.Header = headers
		request.Header.Set("X-Froth-Ingress", "direct")
		request.Header.Set("X-Real-IP", "127.0.0.1")
		if key := str(b["gateway_key"]); key != "" {
			request.Header.Set("Authorization", "Bearer "+key)
		}
		// Capture only this explicit test. The normal proxy still performs policy/auth checks.
		recorder := httptest.NewRecorder()
		a.proxyHTTP(recorder, request)
		status = recorder.Code
		body = recorder.Body.Bytes()
		responseHeaders = recorder.Header()
	} else {
		if str(b["target"]) != "backend" {
			fail(400, "Choose Backend or Gateway")
		}
		base := strings.TrimRight(target.EscapedPath(), "/")
		target.Path = strings.TrimRight(target.Path, "/") + u.Path
		target.RawPath = base + u.EscapedPath()
		target.RawQuery = u.RawQuery
		request, e := http.NewRequestWithContext(ctx, method, target.String(), strings.NewReader(payload))
		if e != nil {
			fail(400, "Invalid backend request")
		}
		request.Header = headers
		for _, k := range []string{"Cookie", "Host", "X-Node-Token", "X-Node-ID", "X-Froth-Ingress", "X-Workspace-ID", "Forwarded", "X-Forwarded-For", "X-Real-IP"} {
			request.Header.Del(k)
		}
		if key := a.credential(ws, str(service["secret_ref"])); key != "" {
			request.Header.Set("Authorization", "Bearer "+key)
		}
		timeout, cancel := context.WithTimeout(ctx, time.Duration(num(service["timeout_seconds"]))*time.Second)
		defer cancel()
		resp, e := a.client.Do(request.WithContext(timeout))
		a.observeBackend(ws, pool, backendURL, e != nil || resp != nil && resp.StatusCode >= 500)
		if e != nil {
			fail(502, "Backend request failed; check connectivity and TLS")
		}
		defer resp.Body.Close()
		status = resp.StatusCode
		responseHeaders = resp.Header
		body, e = io.ReadAll(io.LimitReader(resp.Body, 512*1024+1))
		if e != nil {
			fail(502, "Backend response could not be read")
		}
		a.event(ws, Obj{"id": uid("req_"), "trace_id": uid("trace_"), "node": a.node, "operation": "api_playground", "provider": service["name"], "status": status, "duration_ms": float64(time.Since(start).Microseconds()) / 1000, "cost_status": "not_applicable", "usage_known": false, "timeline": []any{Obj{"stage": "API Playground", "outcome": "backend request"}}})
	}
	truncated := len(body) > 512*1024
	if truncated {
		body = body[:512*1024]
	}
	safe := Obj{}
	for k, v := range responseHeaders {
		if strings.EqualFold(k, "Set-Cookie") || strings.EqualFold(k, "Authorization") {
			continue
		}
		safe[k] = strings.Join(v, ", ")
	}
	return Obj{"status": status, "headers": safe, "body": string(body), "truncated": truncated, "duration_ms": float64(time.Since(start).Microseconds()) / 1000, "node": a.node, "target": b["target"]}
}
