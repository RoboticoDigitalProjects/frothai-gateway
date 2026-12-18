package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func reviewWorker(t *testing.T) *WorkerState {
	t.Helper()
	w := &WorkerState{dir: t.TempDir(), token: strings.Repeat("t", 64), counters: map[string]int{}, cache: map[string]cacheEntry{}}
	if e := w.loadTelemetry(); e != nil {
		t.Fatal(e)
	}
	return w
}
func reviewEvent(id string) Obj {
	return Obj{"id": id, "type": "request", "created": seconds(), "status": 200}
}
func reviewBundle() *Bundle {
	b := &Bundle{Schema: 1, Issued: seconds(), Expires: seconds() + 900, Resources: []Obj{}, Tokens: []Obj{}, Credentials: map[string]string{}}
	b.Revision = hash(jsonstr(Obj{"resources": b.Resources, "tokens": b.Tokens, "credentials": b.Credentials}))
	return b
}
func TestTelemetryDiskDoesNotLockServingState(t *testing.T) {
	w := reviewWorker(t)
	w.bundle = reviewBundle()
	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})
	w.spoolWrite = func(path string, data []byte) error { close(started); <-release; return atomicFile(path, data) }
	go func() { defer close(finished); w.enqueue("ws", reviewEvent("event1")) }()
	<-started
	done := make(chan struct{})
	go func() { defer close(done); (&App{worker: w}).readiness(context.Background()) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		close(release)
		<-finished
		t.Fatal("disk write blocked worker readiness")
	}
	close(release)
	<-finished
}
func TestConcurrentJournalRecoveryAndAcknowledgement(t *testing.T) {
	w := reviewWorker(t)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) { defer wg.Done(); w.enqueue("ws", reviewEvent(fmt.Sprint(i))) }(i)
	}
	wg.Wait()
	batch := append([]queuedEvent{}, w.queue[:4]...)
	if e := w.acknowledge(batch); e != nil {
		t.Fatal(e)
	}
	restored := &WorkerState{dir: w.dir, token: w.token}
	if e := restored.loadTelemetry(); e != nil {
		t.Fatal(e)
	}
	if len(restored.queue) != 12 {
		t.Fatalf("want 12 durable unacknowledged events, got %d", len(restored.queue))
	}
	for _, event := range restored.queue {
		for _, ack := range batch {
			if event.Event["id"] == ack.Event["id"] {
				t.Fatal("acknowledged event reloaded")
			}
		}
	}
}
func TestLegacyTelemetryMigration(t *testing.T) {
	w := reviewWorker(t)
	old := []queuedEvent{{Workspace: "ws", Event: reviewEvent("legacy")}}
	encrypted, e := seal(w.token, []byte(jsonstr(old)))
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(w.dir, "telemetry.enc"), encrypted, 0600); e != nil {
		t.Fatal(e)
	}
	if e = w.loadTelemetry(); e != nil {
		t.Fatal(e)
	}
	if len(w.queue) != 1 {
		t.Fatal("legacy event not recovered")
	}
	if _, e = os.Stat(filepath.Join(w.dir, "telemetry.enc.migrated")); e != nil {
		t.Fatal("recovery copy missing")
	}
	if e = w.acknowledge(w.queue); e != nil {
		t.Fatal(e)
	}
	restored := &WorkerState{dir: w.dir, token: w.token}
	if e = restored.loadTelemetry(); e != nil || len(restored.queue) != 0 {
		t.Fatal("migration replayed acknowledged event", e)
	}
}
func TestLargeTelemetryBatchesCannotBlockConfigSync(t *testing.T) {
	w := reviewWorker(t)
	total := 0
	calls := 0
	cp := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 256*1024 {
			t.Error("batch exceeds CP request limit")
		}
		var body Obj
		json.Unmarshal(raw, &body)
		n := len(arr(body["events"]))
		if n == 0 {
			t.Error("nonempty queue made no progress")
		}
		total += n
		calls++
		bundle := reviewBundle()
		encrypted, _ := seal(w.token, []byte(jsonstr(bundle)))
		json.NewEncoder(rw).Encode(Obj{"envelope": base64.StdEncoding.EncodeToString(encrypted), "accepted": n})
	}))
	defer cp.Close()
	w.cp = cp.URL
	w.client = cp.Client()
	for i := 0; i < 10; i++ {
		event := reviewEvent(fmt.Sprint(i))
		event["detail"] = strings.Repeat("x", 60000)
		if !w.enqueue("ws", event) {
			t.Fatal("event not queued")
		}
	}
	for len(w.queue) > 0 {
		if e := w.syncOnce(); e != nil {
			t.Fatal(e)
		}
	}
	if total != 10 || calls < 5 {
		t.Fatalf("unexpected batching: %d events / %d calls", total, calls)
	}
}
func reviewInferenceApp(t *testing.T, guard Obj) (*App, *atomic.Int64, func()) {
	t.Helper()
	calls := &atomic.Int64{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if strings.HasSuffix(r.URL.Path, "embeddings") {
			json.NewEncoder(w).Encode(Obj{"data": []Obj{{"embedding": []float64{.1}}}, "usage": Obj{"prompt_tokens": 2}})
			return
		}
		json.NewEncoder(w).Encode(Obj{"id": "fixture", "model": "fixture", "choices": []Obj{{"message": Obj{"role": "assistant", "content": "hello"}, "finish_reason": "length"}}, "usage": Obj{"prompt_tokens": 2, "completion_tokens": 1}})
	}))
	b := reviewBundle()
	b.Resources = []Obj{{"workspace": "ws", "kind": "providers", "data": Obj{"id": "p", "adapter": "openai", "base_url": upstream.URL, "model": "fixture", "enabled": true}}, {"workspace": "ws", "kind": "pipelines", "data": Obj{"id": "route", "alias": "test", "provider_id": "p", "enabled": true, "rpm": 100, "cache_enabled": true, "cache_ttl": 60}}}
	if guard != nil {
		b.Resources = append(b.Resources, Obj{"workspace": "ws", "kind": "guardrails", "data": guard})
		obj(b.Resources[1]["data"])["guardrail_ids"] = []any{guard["id"]}
	}
	w := reviewWorker(t)
	w.bundle = b
	return &App{worker: w, snapshot: b, node: "test", client: providerClient()}, calls, upstream.Close
}
func TestCacheSeparatesAPIProtocols(t *testing.T) {
	a, calls, close := reviewInferenceApp(t, nil)
	defer close()
	request := Obj{"model": "test", "messages": []any{Obj{"role": "user", "content": "hello"}}, "input": "hello"}
	a.infer(context.Background(), "ws", clone(request), "chat", "test", "key")
	reply := a.infer(context.Background(), "ws", clone(request), "embeddings", "test", "key")
	if calls.Load() != 2 || len(arr(obj(reply["data"])["data"])) != 1 {
		t.Fatal("chat cache leaked into embeddings response")
	}
}
func TestPolicyChangeInvalidatesCachedOutput(t *testing.T) {
	a, calls, close := reviewInferenceApp(t, Obj{"id": "g", "plugin": "contains", "pattern": "hello", "stage": "output", "action": "redact", "enabled": true})
	defer close()
	request := Obj{"model": "test", "messages": []any{Obj{"role": "user", "content": "question"}}}
	a.infer(context.Background(), "ws", clone(request), "chat", "test", "key")
	var changed Bundle
	json.Unmarshal([]byte(jsonstr(a.snapshot)), &changed)
	obj(changed.Resources[2]["data"])["enabled"] = false
	a.snapshot = &changed
	reply := a.infer(context.Background(), "ws", clone(request), "chat", "test", "key")
	text := str(obj(obj(arr(obj(reply["data"])["choices"])[0])["message"])["content"])
	if calls.Load() != 2 || text != "hello" {
		t.Fatal("old redacted result survived policy change")
	}
}
func TestCacheHasByteBoundAndTenantIsolation(t *testing.T) {
	w := reviewWorker(t)
	a := &App{worker: w}
	for i := 0; i < 40; i++ {
		a.cachePut("ws", fmt.Sprint(i), 60, Obj{"text": strings.Repeat("x", 1024*1024)})
	}
	if w.cacheBytes > maxCacheBytes || len(w.cache) == 0 {
		t.Fatal("cache exceeded memory budget or flushed entirely")
	}
	if len(a.cacheGet("another-workspace", "39")) != 0 {
		t.Fatal("cross-workspace cache read")
	}
}
func TestBufferedSSEPreservesFinishReason(t *testing.T) {
	a, _, close := reviewInferenceApp(t, nil)
	defer close()
	key := "review-key"
	a.worker.bundle.Tokens = []Obj{{"digest": hash(key), "workspace": "ws", "expires": seconds() + 60}}
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"test","messages":[{"role":"user","content":"hello"}],"stream":true}`))
	req.Header.Set("Authorization", "Bearer "+key)
	rw := httptest.NewRecorder()
	a.ServeHTTP(rw, req)
	if rw.Code != 200 || !strings.Contains(rw.Body.String(), `"finish_reason":"length"`) {
		t.Fatal("upstream truncation reason lost", rw.Code, rw.Body.String())
	}
	if rw.Header().Get("Server-Timing") == "" {
		t.Fatal("missing gateway timing evidence")
	}
}
func TestMalformedAndOversizedJSONRejected(t *testing.T) {
	a := &App{worker: reviewWorker(t)}
	a.worker.bundle = reviewBundle()
	for _, test := range []struct {
		body   string
		status int
	}{{`{} {}`, 400}, {`null`, 400}, {strings.Repeat(" ", 256*1024) + `{}`, 413}} {
		rw := httptest.NewRecorder()
		a.ServeHTTP(rw, httptest.NewRequest("POST", "/v1/chat/completions", bytes.NewBufferString(test.body)))
		if rw.Code != test.status {
			t.Fatalf("want %d, got %d", test.status, rw.Code)
		}
	}
}
func TestSnapshotIndexesAreConcurrentAndImmutable(t *testing.T) {
	b := reviewBundle()
	b.Resources = []Obj{{"workspace": "ws", "kind": "prompts", "data": Obj{"id": "p", "template": "original"}}}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); m := b.record("ws", "prompts", "p"); m["template"] = "request-local" }()
	}
	wg.Wait()
	if b.record("ws", "prompts", "p")["template"] != "original" {
		t.Fatal("snapshot changed")
	}
}

func TestResourceMetadataIsServerManaged(t *testing.T) {
	old := Obj{"id": "original", "secret_ref": "stored-reference", "has_secret": true, "enabled": true}
	result := mergeResource(old, Obj{"id": "fake", "secret_ref": "another-reference", "has_secret": false, "enabled": false})
	if result["secret_ref"] != "stored-reference" || result["id"] != "original" || result["has_secret"] != true || result["enabled"] != false {
		t.Fatal("client changed server-managed fields")
	}
	mustFault(t, 400, func() { mergeResource(old, Obj{"enabled": "true"}) })
}

func TestServerTimingUsesActualProviderSpan(t *testing.T) {
	response := Obj{"data": Obj{"frothai": Obj{"spans": []Obj{{"name": "Primary provider", "duration_ms": 7.5}}}}}
	recorder := httptest.NewRecorder()
	setTimingHeaders(recorder, response, time.Now().Add(-10*time.Millisecond))
	if !strings.Contains(recorder.Header().Get("Server-Timing"), "upstream;dur=7.500") {
		t.Fatal("provider time was misclassified as gateway processing", recorder.Header())
	}
}
