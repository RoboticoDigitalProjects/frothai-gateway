package main

import (
	"context"
	"net"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestRequestDiagnosticsDoNotLeakRawURLErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{{context.DeadlineExceeded, "UPSTREAM_TIMEOUT"}, {&net.DNSError{Err: "secret", Name: "private"}, "UPSTREAM_DNS_ERROR"}, {context.Canceled, "REQUEST_CANCELLED"}} {
		err := &url.Error{Op: "Get", URL: "https://user:secret@example.test/private?token=secret", Err: tc.err}
		code, message := upstreamDiagnostic(err, 5)
		if code != tc.code || strings.Contains(message, "secret") || strings.Contains(message, "token=") {
			t.Fatalf("unsafe diagnostic: %s %s", code, message)
		}
	}
}
func TestMethodMismatchProducesTraceWithoutCallingBackend(t *testing.T) {
	b := reviewBundle()
	b.Resources = []Obj{{"workspace": "main", "kind": "routes", "data": Obj{"id": "r", "name": "Settings", "service_id": "s", "host": "", "method": "GET", "path": "/mobileSettings", "enabled": true}}}
	worker := reviewWorker(t)
	worker.bundle = b
	a := &App{worker: worker, snapshot: b, node: "test"}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "https://localhost/mobileSettings?secret=never-store", nil)
	r.Header.Set("Authorization", "Bearer never-store")
	a.ServeHTTP(w, r)
	if w.Code != 404 || w.Header().Get("X-Froth-Trace-ID") == "" || !strings.Contains(w.Body.String(), "Configured methods: GET") {
		t.Fatalf("missing useful mismatch response: %d %s", w.Code, w.Body.String())
	}
	worker.mu.Lock()
	defer worker.mu.Unlock()
	if len(worker.queue) == 0 {
		t.Fatal("unmatched request not logged")
	}
	event := worker.queue[len(worker.queue)-1].Event
	if event["error_code"] != "ROUTE_METHOD_MISMATCH" || event["request_method"] != "POST" || strings.Contains(jsonstr(event), "never-store") {
		t.Fatalf("invalid or unsafe trace: %v", event)
	}
}
