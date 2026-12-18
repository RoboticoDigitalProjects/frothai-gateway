package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFlowPolicyValidationAndImmutableVersions(t *testing.T) {
	for _, bad := range []Obj{{"access": "public", "rpm": 1.5}, {"access": "public", "rpm": "12"}, {"access": "public", "code": "run"}, {"access": "public", "request_headers": Obj{"Authorization": "secret"}}, {"access": "public", "response_headers": Obj{"X-Test": "a\r\nb"}}, {"access": "other"}, {"access": "public", "response_headers": Obj{"Set-Cookie": "x"}}, {"access": "public", "response_headers": Obj{"X-Froth-Ingress": "direct"}}, {"access": "public", "response_headers": Obj{"x-team": "a", "X-Team": "b"}}} {
		mustFault(t, 400, func() { flowConfig(bad) })
	}
	p := Obj{"versions": []any{Obj{"version": 1, "config": Obj{"access": "api_key"}}, Obj{"version": 2, "config": Obj{"access": "public"}}}}
	first := flowVersion(p, 1)
	first["access"] = "public"
	if str(flowVersion(p, 1)["access"]) != "api_key" {
		t.Fatal("published version mutated")
	}
	mustFault(t, 503, func() { flowVersion(p, 3) })
}
func TestDirectRoutesPreservePathAndTenantPolicy(t *testing.T) {
	var seenPath, seenKey, seenTeam string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.RequestURI()
		seenKey = r.Header.Get("Authorization")
		seenTeam = r.Header.Get("X-Team")
		w.Header().Set("X-Upstream", "remove-me")
		io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()
	b := reviewBundle()
	add := func(ws, kind string, data Obj) {
		b.Resources = append(b.Resources, Obj{"workspace": ws, "kind": kind, "data": data})
	}
	add("ws_a", "flowpolicies", Obj{"id": "f", "versions": []any{Obj{"version": 1, "config": flowConfig(Obj{"access": "public", "rpm": 2, "request_headers": Obj{"X-Team": "support"}, "response_headers": Obj{"X-Upstream": nil, "X-Flow": "active"}})}, Obj{"version": 2, "config": flowConfig(Obj{"access": "api_key"})}}})
	route := Obj{"id": "r", "name": "Login", "host": "a.localhost", "path": "/api/v1/login", "method": "POST", "enabled": true, "target_kind": "http", "service_id": "s", "flow_policy_id": "f", "flow_policy_version": 1, "strip_prefix": false}
	add("ws_a", "routes", route)
	add("ws_a", "services", Obj{"id": "s", "base_url": upstream.URL, "enabled": true, "timeout_seconds": 5})
	other := clone(route)
	other["host"] = "b.localhost"
	add("ws_b", "routes", other)
	b.Tokens = []Obj{{"digest": hash("key-b"), "workspace": "ws_b", "expires": seconds() + 100, "kind": "api"}}
	wstate := reviewWorker(t)
	wstate.bundle = b
	app := &App{worker: wstate, snapshot: b, node: "test", client: upstream.Client()}
	request := func(host string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "https://"+host+"/api/v1/login?mode=test", strings.NewReader(`{"login":"test"}`))
		r.Header.Set("X-Froth-Ingress", "direct")
		r.Header.Set("X-Real-IP", "192.0.2.1")
		r.Header.Set("Authorization", "Bearer key-b")
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		return w
	}
	response := request("a.localhost")
	if response.Code != 200 || seenPath != "/api/v1/login?mode=test" || seenKey != "" || seenTeam != "support" || response.Header().Get("X-Upstream") != "" || response.Header().Get("X-Flow") != "active" {
		t.Fatalf("proxy contract failed: status=%d path=%s headers=%v", response.Code, seenPath, response.Header())
	}
	if _, found := app.directRoute(httptest.NewRequest("POST", "https://unknown.localhost/api/v1/login", nil)); found {
		t.Fatal("unknown hostname matched")
	}
	encoded := httptest.NewRequest("POST", "https://a.localhost/api/v1/login/a%2Fb?q=a%2Fb", strings.NewReader(`{}`))
	encoded.Header.Set("X-Froth-Ingress", "direct")
	encoded.Header.Set("X-Real-IP", "192.0.2.2")
	encodedResponse := httptest.NewRecorder()
	app.ServeHTTP(encodedResponse, encoded)
	if encodedResponse.Code != 200 || seenPath != "/api/v1/login/a%2Fb?q=a%2Fb" {
		t.Fatalf("escaped path changed: %s", seenPath)
	}
	request("a.localhost")
	limited := request("a.localhost")
	if limited.Code != 429 || limited.Header().Get("X-Froth-Trace-ID") == "" {
		t.Fatal("rate limit rejection missing trace")
	}
	// Publish/attach protected v2: a key from another workspace must not authorize it.
	route["flow_policy_version"] = 2
	raw, _ := json.Marshal(b)
	next := &Bundle{}
	json.Unmarshal(raw, next)
	wstate.bundle = next
	app.snapshot = next
	if r := request("a.localhost"); r.Code != 403 {
		t.Fatalf("foreign key authorized protected route: %d", r.Code)
	}
}
