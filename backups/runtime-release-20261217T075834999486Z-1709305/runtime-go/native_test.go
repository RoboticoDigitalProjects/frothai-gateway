package main

import (
	"net/http/httptest"
	"testing"
)

func TestNativeProxyTrustCannotBeForged(t *testing.T) {
	t.Setenv("TRUSTED_PROXY_CIDRS", "")
	r := httptest.NewRequest("GET", "http://localhost/", nil)
	r.RemoteAddr = "192.0.2.8:1234"
	r.Header.Set("X-Real-IP", "1.2.3.4")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-Froth-Ingress", "direct")
	w := httptest.NewRecorder()
	prepareNativeRequest(w, r)
	if r.Header.Get("X-Real-IP") != "192.0.2.8" || r.Header.Get("X-Forwarded-Proto") != "" || r.Header.Get("X-Froth-Ingress") != "" {
		t.Fatal("untrusted proxy headers honored")
	}
	t.Setenv("TRUSTED_PROXY_CIDRS", "192.0.2.0/24")
	r.Header.Set("X-Real-IP", "203.0.113.10")
	prepareNativeRequest(w, r)
	if r.Header.Get("X-Real-IP") != "203.0.113.10" {
		t.Fatal("trusted LB address lost")
	}
}
func TestBrandingConfigRejectsExecutableLogoURLs(t *testing.T) {
	for _, url := range []string{"javascript:alert(1)", "data:image/svg+xml,bad", "/etc/passwd", "/branding/../../api/me"} {
		mustFault(t, 400, func() { validateBranding(Obj{"logoUrl": url}) })
	}
	config := validateBranding(Obj{"logoUrl": "/branding/assets/logo.png", "headerMessage": "Custom header"})
	if str(config["headerMessage"]) != "Custom header" {
		t.Fatal("branding changed")
	}
}
func TestSharedSnapshotDoesNotContainControlPlaneExtensionOrNodeSecrets(t *testing.T) {
	b := reviewBundle()
	b.Resources = []Obj{{"workspace": "main", "kind": "providers", "data": Obj{"id": "p", "secret_ref": "ai"}}, {"workspace": "main", "kind": "services", "data": Obj{"id": "s", "secret_ref": "api"}}, {"workspace": "main", "kind": "extensions", "data": Obj{"id": "e", "secret_ref": "runner"}}, {"workspace": "main", "kind": "worker_registry", "data": Obj{"id": "n", "secret_ref": "node"}}}
	b.Credentials = map[string]string{"main:ai": "a", "main:api": "b", "main:runner": "r", "main:node": "n"}
	filterBundle(b, "shared", "main")
	if len(b.Resources) != 2 || len(b.Credentials) != 2 || b.Credentials["main:runner"] != "" || b.Credentials["main:node"] != "" {
		t.Fatal("control-plane-only secrets exposed")
	}
}

func TestExtensionBrokerDispatchRequiresWorkerIdentity(t *testing.T) {
	a := &App{role: "control-plane", nodeTokens: map[string]string{}}
	r := httptest.NewRequest("POST", "https://control-plane/internal/extensions", nil)
	mustFault(t, 403, func() { a.dispatch(r, Obj{}) })
}

func TestHostlessRouteSelectionAndSpecificHostPriority(t *testing.T) {
	a := Obj{"workspace": "main", "data": Obj{"id": "any", "host": "", "path": "/api/v1/login", "method": "POST", "enabled": true, "service_id": "one"}}
	b := Obj{"workspace": "main", "data": Obj{"id": "exact", "host": "login.example.test", "path": "/api/v1/login", "method": "POST", "enabled": true, "service_id": "two"}}
	bundle := reviewBundle()
	bundle.Resources = []Obj{}
	for _, v := range []Obj{a, b} {
		bundle.Resources = append(bundle.Resources, Obj{"workspace": v["workspace"], "kind": "routes", "data": v["data"]})
	}
	app := &App{snapshot: bundle}
	for _, host := range []string{"localhost", "127.0.0.1", "other.example.test", "login.example.test"} {
		r := httptest.NewRequest("POST", "https://"+host+"/api/v1/login", nil)
		if _, found := app.directRoute(r); !found {
			t.Fatalf("hostless route failed: %s", host)
		}
		want := "any"
		if host == "login.example.test" {
			want = "exact"
		}
		for _, items := range [][]Obj{{a, b}, {b, a}} {
			got := obj(selectMatchingRoute(items, host, "POST", r.URL.Path, true)["data"])
			if str(got["id"]) != want {
				t.Fatalf("unstable route selection: %v", got)
			}
		}
	}
	if _, found := app.directRoute(httptest.NewRequest("GET", "https://localhost/api/v1/login", nil)); found {
		t.Fatal("wrong method matched")
	}
	if _, found := app.directRoute(httptest.NewRequest("POST", "https://localhost/api/v1/logins", nil)); found {
		t.Fatal("path boundary ignored")
	}
}
