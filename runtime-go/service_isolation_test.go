package main

import (
	"strings"
	"testing"
)

func TestWorkerDomainSnapshotsExcludeOtherGateway(t *testing.T) {
	original := reviewBundle()
	original.Resources = []Obj{
		{"workspace": "main", "kind": "providers", "data": Obj{"id": "model", "secret_ref": "ai-secret"}},
		{"workspace": "main", "kind": "services", "data": Obj{"id": "backend", "secret_ref": "api-secret"}},
		{"workspace": "main", "kind": "extensions", "data": Obj{"id": "ext", "secret_ref": "runner-secret"}},
		{"workspace": "main", "kind": "routes", "data": Obj{"id": "ai-route", "target_kind": "ai"}},
		{"workspace": "main", "kind": "routes", "data": Obj{"id": "api-route", "target_kind": "http"}},
		{"workspace": "other", "kind": "providers", "data": Obj{"id": "archived", "secret_ref": "archived"}},
	}
	original.Credentials = map[string]string{"main:ai-secret": "a", "main:api-secret": "b", "main:runner-secret": "c", "other:archived": "d"}
	original.Tokens = []Obj{{"workspace": "main", "service_domain": "ai", "digest": "AI"}, {"workspace": "main", "service_domain": "api", "digest": "API"}, {"workspace": "other", "service_domain": "api", "digest": "archived"}}
	for _, domain := range []string{"ai", "api"} {
		b := &Bundle{Schema: original.Schema, Issued: original.Issued, Expires: original.Expires, Resources: original.Resources, Tokens: original.Tokens, Credentials: original.Credentials}
		filterBundle(b, domain, "main")
		b.Revision = bundleChecksum(b)
		if validateBundle(b) != nil {
			t.Fatal("filtered checksum invalid")
		}
		if len(b.Tokens) != 1 || str(b.Tokens[0]["service_domain"]) != domain {
			t.Fatal("cross-domain credentials")
		}
		for _, r := range b.Resources {
			if str(r["workspace"]) != "main" {
				t.Fatal("archived company exposed")
			}
			kind := str(r["kind"])
			if domain == "ai" && (kind == "services" || kind == "extensions") {
				t.Fatal("API config leaked to AI worker")
			}
			if domain == "api" && kind == "providers" {
				t.Fatal("model config leaked to API worker")
			}
		}
		for key := range b.Credentials {
			if strings.HasPrefix(key, "other:") || domain == "ai" && key != "main:ai-secret" || domain == "api" && key == "main:ai-secret" {
				t.Fatal("cross-domain secret")
			}
		}
	}
}
func TestCrossDomainCredentialCannotAuthorizeOtherGateway(t *testing.T) {
	a := &App{}
	mustFault(t, 403, func() { a.requireDomain(Obj{"service_domain": "ai"}, "api") })
	mustFault(t, 403, func() { a.requireDomain(Obj{"service_domain": "api"}, "ai") })
}
