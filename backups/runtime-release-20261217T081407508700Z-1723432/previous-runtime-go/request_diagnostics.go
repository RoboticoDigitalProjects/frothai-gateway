package main

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"strings"
)

// Deliberately never persist raw network errors: URL errors can contain query
// strings, credentials or upstream bodies. Emit bounded, actionable categories.
func upstreamDiagnostic(err error, timeout int) (string, string) {
	var dns *net.DNSError
	var unknown x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	var op *net.OpError
	if errors.As(err, &dns) {
		return "UPSTREAM_DNS_ERROR", "Backend hostname could not be resolved from the worker. Check worker DNS and the service URL."
	}
	if errors.As(err, &unknown) || errors.As(err, &hostname) || errors.As(err, &invalid) {
		return "UPSTREAM_TLS_ERROR", "Backend TLS certificate verification failed. Check the hostname, certificate chain and worker trust store."
	}
	if errors.Is(err, context.Canceled) {
		return "REQUEST_CANCELLED", "The request was cancelled before the backend completed."
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "UPSTREAM_TIMEOUT", "Backend request exceeded its timeout. Check service timeout, connectivity and backend response time."
	}
	if errors.As(err, &op) {
		if op.Timeout() {
			return "UPSTREAM_CONNECT_TIMEOUT", "Connecting to the backend timed out. Check worker connectivity and the backend listener."
		}
		return "UPSTREAM_CONNECT_ERROR", "Worker could not connect to the backend. Check its hostname/IP, port and network reachability."
	}
	if n, ok := err.(net.Error); ok && n.Timeout() {
		return "UPSTREAM_TIMEOUT", "Backend request timed out. Check service timeout and backend response time."
	}
	return "UPSTREAM_REQUEST_ERROR", "Backend request failed before a complete response was received; the request was not replayed."
}
func shortRequestPath(r *http.Request) string {
	p := r.URL.EscapedPath()
	if len(p) > 1024 {
		return p[:1024]
	}
	return p
}
func (a *App) routeMiss(w http.ResponseWriter, r *http.Request) {
	ws := ""
	unique := true
	route := Obj{}
	methods := []string{}
	seen := map[string]bool{}
	for _, item := range a.snapshot.Resources {
		scope := str(item["workspace"])
		if ws == "" {
			ws = scope
		} else if ws != scope {
			unique = false
		}
		if str(item["kind"]) != "routes" {
			continue
		}
		rt := obj(item["data"])
		host := str(rt["host"])
		path := str(rt["path"])
		if !flag(rt["enabled"]) || host != "" && host != requestFlowHost(r) || !(r.URL.Path == path || strings.HasPrefix(r.URL.Path, path+"/")) {
			continue
		}
		route = rt
		method := str(rt["method"])
		if !seen[method] {
			methods = append(methods, method)
			seen[method] = true
		}
	}
	id, trace := uid("req_"), uid("trace_")
	code := "ROUTE_NOT_FOUND"
	message := "No enabled route matches this hostname, method and path"
	if len(methods) > 0 {
		code = "ROUTE_METHOD_MISMATCH"
		message = "Request method " + r.Method + " does not match this route. Configured methods: " + strings.Join(methods, ", ")
	}
	if unique && ws != "" {
		a.serviceDomain = "api"
		if aiOnly() {
			a.serviceDomain = "ai"
		}
		a.event(ws, Obj{"id": id, "trace_id": trace, "node": a.node, "route": fallback(route["name"], "Unmatched request"), "pipeline": fallback(route["name"], "Unmatched request"), "service_id": route["service_id"], "operation": "routing", "status": 404, "request_method": r.Method, "request_path": shortRequestPath(r), "request_host": requestFlowHost(r), "allowed_methods": methods, "error_code": code, "error_message": message, "failure_stage": "route matching", "duration_ms": 0, "usage_known": false, "cost_status": "not_applicable", "timeline": []any{Obj{"stage": "Route matching", "outcome": "blocked", "check": message}}})
	}
	w.Header().Set("X-Froth-Trace-ID", trace)
	w.Header().Set("X-Froth-Request-ID", id)
	panic(fault{code: 404, message: message, traceID: trace, requestID: id})
}
