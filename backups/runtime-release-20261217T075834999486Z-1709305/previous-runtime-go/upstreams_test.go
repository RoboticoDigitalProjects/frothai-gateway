package main

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestWeightedBackendsAndPassiveCooldown(t *testing.T) {
	pool := Obj{"id": "pool", "revision": 1, "failure_threshold": 1, "cooldown_seconds": 15, "targets": []any{Obj{"url": "http://one", "weight": 1, "enabled": true}, Obj{"url": "http://two", "weight": 3, "enabled": true}, Obj{"url": "http://off", "weight": 100, "enabled": false}}}
	b := reviewBundle()
	b.Resources = []Obj{{"workspace": "main", "kind": "upstreams", "data": pool}}
	a := &App{worker: reviewWorker(t), snapshot: b}
	service := Obj{"upstream_id": "pool"}
	counts := map[string]int{}
	for i := 0; i < 40; i++ {
		url, _ := a.serviceBackend("main", service)
		counts[url]++
	}
	if counts["http://one"] != 10 || counts["http://two"] != 30 {
		t.Fatalf("weights: %v", counts)
	}
	a.observeBackend("main", pool, "http://two", true)
	for i := 0; i < 8; i++ {
		url, _ := a.serviceBackend("main", service)
		if url != "http://one" {
			t.Fatal("unhealthy target selected")
		}
	}
	a.observeBackend("main", pool, "http://one", true)
	mustFault(t, 503, func() { a.serviceBackend("main", service) })
	a.worker.mu.Lock()
	s := a.poolState("main", pool)
	h := s.health["http://two"]
	h.until = seconds() - 1
	s.health["http://two"] = h
	a.worker.mu.Unlock()
	url, _ := a.serviceBackend("main", service)
	if url != "http://two" {
		t.Fatal("cooldown did not recover")
	}
	var group sync.WaitGroup
	for i := 0; i < 20; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			a.serviceBackend("main", service)
			a.observeBackend("main", pool, "http://two", false)
		}()
	}
	group.Wait()
}
func TestServicePolicyInheritanceAndRouteOverride(t *testing.T) {
	for _, scenario := range []string{"public", "protected", "override", "missing"} {
		t.Run(scenario, func(t *testing.T) {
			b := reviewBundle()
			service := Obj{"id": "s"}
			route := Obj{"id": "r", "service_id": "s", "target_kind": "http", "policy_mode": "inherit"}
			policy := Obj{"id": "auth", "versions": []any{Obj{"version": 1, "config": Obj{"access": "api_key", "rpm": 0}}}}
			if scenario != "public" {
				service["flow_policy_id"] = "auth"
				service["flow_policy_version"] = 1
			}
			resources := []Obj{{"workspace": "main", "kind": "services", "data": service}, {"workspace": "main", "kind": "flowpolicies", "data": policy}}
			if scenario == "override" {
				route["policy_mode"] = "override"
				route["flow_policy_id"] = "pub"
				route["flow_policy_version"] = 1
				resources = append(resources, Obj{"workspace": "main", "kind": "flowpolicies", "data": Obj{"id": "pub", "versions": []any{Obj{"version": 1, "config": Obj{"access": "public", "rpm": 0}}}}})
			}
			if scenario == "missing" {
				service["flow_policy_version"] = 99
			}
			b.Resources = resources
			a := &App{worker: reviewWorker(t), snapshot: b, serviceDomain: "api"}
			r := httptest.NewRequest("GET", "https://localhost/test", nil)
			if scenario == "protected" {
				mustFault(t, 401, func() { a.routePolicy(r, "main", route, nil) })
			} else if scenario == "missing" {
				mustFault(t, 503, func() { a.routePolicy(r, "main", route, nil) })
			} else {
				config, _ := a.routePolicy(r, "main", route, nil)
				if config["access"] != "public" {
					t.Fatal("public policy not resolved")
				}
			}
		})
	}
}
func TestPublicAPIForwardsBackendCredentialsWithoutPortalCookie(t *testing.T) {
	var auth, cookie, path string
	calls := 0
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		auth = r.Header.Get("Authorization")
		cookie = r.Header.Get("Cookie")
		path = r.URL.RequestURI()
		w.WriteHeader(500)
	}))
	defer backend.Close()
	b := reviewBundle()
	b.Resources = []Obj{{"workspace": "main", "kind": "services", "data": Obj{"id": "s", "enabled": true, "base_url": backend.URL, "timeout_seconds": 5}}, {"workspace": "main", "kind": "routes", "data": Obj{"id": "r", "service_id": "s", "enabled": true, "method": "POST", "host": "", "path": "/test", "target_kind": "http", "policy_mode": "inherit"}}}
	worker := reviewWorker(t)
	worker.bundle = b
	a := &App{snapshot: b, worker: worker, client: backend.Client()}
	r := httptest.NewRequest("POST", "https://localhost/test?a=1", nil)
	r.Header.Set("Authorization", "Bearer backend-jwt")
	r.AddCookie(&http.Cookie{Name: "app_session", Value: "example"})
	r.AddCookie(&http.Cookie{Name: "frothai_ai_session", Value: "must-not-leak"})
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != 500 || calls != 1 || auth != "Bearer backend-jwt" || cookie != "app_session=example" || path != "/test?a=1" {
		t.Fatalf("proxy contract: code=%d calls=%d auth=%s cookie=%s path=%s", w.Code, calls, auth, cookie, path)
	}
}
