package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func mustFault(t *testing.T, code int, fn func()) {
	t.Helper()
	defer func() {
		v := recover()
		f, ok := v.(fault)
		if !ok || f.code != code {
			t.Fatalf("want fault %d, got %#v", code, v)
		}
	}()
	fn()
	t.Fatal("expected rejection")
}
func TestSnapshotEnvelope(t *testing.T) {
	key := strings.Repeat("a", 64)
	data, e := seal(key, []byte("provider-secret"))
	if e != nil {
		t.Fatal(e)
	}
	plain, e := unseal(key, data)
	if e != nil || string(plain) != "provider-secret" {
		t.Fatal("roundtrip failed")
	}
	data[len(data)-1] ^= 1
	if _, e = unseal(key, data); e == nil {
		t.Fatal("tampered envelope accepted")
	}
	data, _ = seal(key, []byte("secret"))
	if _, e = unseal(strings.Repeat("b", 64), data); e == nil {
		t.Fatal("another node decrypted envelope")
	}
}
func TestSnapshotAuthTenantBoundary(t *testing.T) {
	raw := "froth_test_key"
	a := &App{snapshot: &Bundle{Tokens: []Obj{{"digest": hash(raw), "workspace": "workspace-a", "expires": seconds() + 60}}}}
	req := httptest.NewRequest("GET", "/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+raw)
	if a.workerAuth(req, false)["workspace"] != "workspace-a" {
		t.Fatal("wrong workspace")
	}
	req.Header.Set("X-Workspace-ID", "workspace-b")
	mustFault(t, 403, func() { a.workerAuth(req, false) })
	req.Header.Del("X-Workspace-ID")
	mustFault(t, 403, func() { a.workerAuth(req, true) })
	req.Header.Set("Authorization", "Bearer incorrect")
	mustFault(t, 401, func() { a.workerAuth(req, false) })
}
func TestLeaseAndSnapshotIsolation(t *testing.T) {
	w := &WorkerState{bundle: &Bundle{Expires: seconds() - 1}}
	a := &App{worker: w}
	mustFault(t, 503, func() { a.pinWorker() })
	w.bundle = &Bundle{Expires: seconds() + 60, Resources: []Obj{{"workspace": "a", "kind": "prompts", "data": Obj{"id": "p", "template": "original"}}}}
	pinned := a.pinWorker()
	p := pinned.record("a", "prompts", "p")
	p["template"] = "mutated"
	if pinned.record("a", "prompts", "p")["template"] != "original" {
		t.Fatal("snapshot mutated during request")
	}
	if len(pinned.records("b", "prompts")) != 0 {
		t.Fatal("cross-tenant resource access")
	}
}
func TestLocalQuotaConcurrency(t *testing.T) {
	a := &App{worker: &WorkerState{counters: map[string]int{}}}
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); a.quota("key") }()
	}
	wg.Wait()
	if a.quota("key") != 101 {
		t.Fatal("counter lost increments")
	}
}

func TestFallbackNeverReplaysAmbiguousFailures(t *testing.T) {
	if safeFallback(io.EOF) || safeFallback(context.DeadlineExceeded) || safeFallback(providerHTTPError(500)) {
		t.Fatal("ambiguous failure allowed fallback")
	}
	if !safeFallback(providerHTTPError(429)) || !safeFallback(providerHTTPError(503)) {
		t.Fatal("explicit rejection should allow approved fallback")
	}
}

func TestAnyHTTPDestinationAccepted(t *testing.T) {
	a := &App{}
	for _, base := range []string{"http://10.20.0.50:8080/api", "http://192.168.1.30:9000", "http://127.0.0.1:8000", "http://[::1]:8080", "http://arbitrary.example.test/v1", "https://custom.example.test/v1"} {
		a.safeProvider(Obj{"base_url": base, "adapter": "openai"})
	}
	mustFault(t, 400, func() { a.safeProvider(Obj{"base_url": "file:///etc/passwd", "adapter": "openai"}) })
	mustFault(t, 400, func() { a.safeProvider(Obj{"base_url": "http://user:password@example.test", "adapter": "openai"}) })
}
func TestHTTPClientCanReachUnlistedLoopbackService(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(Obj{"ok": true}) }))
	defer srv.Close()
	client := providerClient()
	resp, e := client.Get(srv.URL)
	if e != nil {
		t.Fatal(e)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("HTTP request failed: %d", resp.StatusCode)
	}
}

func TestWorkerLeaseFailsClosedAfterExpiry(t *testing.T) {
 a := &App{worker:&WorkerState{}}
 mustFault(t,503,func(){a.pinWorker()})
 a.worker.bundle=&Bundle{Expires:seconds()-1}
 mustFault(t,503,func(){a.pinWorker()})
 a.worker.bundle=&Bundle{Expires:seconds()+30}
 pinned:=a.pinWorker()
 if pinned.snapshot!=a.worker.bundle { t.Fatal("valid configuration lease not pinned") }
}
