package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func compatApp() *App {
	return &App{snapshot: &Bundle{Resources: []Obj{
		{"workspace": "w", "kind": "prompts", "data": Obj{"id": "prompt", "version": 1, "template": "Hello {{team}}", "variables": Obj{"team": "YTL"}, "migration_source": Obj{"system": "portkey", "source_id": "pp-prompt"}}},
		{"workspace": "w", "kind": "pipelines", "data": Obj{"id": "config", "alias": "rag", "provider_id": "service", "enabled": true, "prompt_id": "prompt", "migration_source": Obj{"system": "portkey", "source_id": "pc-config"}}},
	}, Tokens: []Obj{{"digest": hash("legacy-test-application-key"), "workspace": "w", "service_id": "service", "expires": seconds() + 60}}}}
}
func TestPortkeyHeaderAuthenticationAndManagementBoundary(t *testing.T) {
	a := compatApp()
	r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	r.Header.Set("X-Portkey-Api-Key", "legacy-test-application-key")
	if str(a.workerAuth(r, false)["workspace"]) != "w" {
		t.Fatal("key not resolved")
	}
	r.URL.Path = "/api/providers"
	mustFault(t, 401, func() { a.workerAuth(r, false) })
	r.URL.Path = "/v1/models"
	r.Header.Set("X-Portkey-Api-Key", "invalid")
	mustFault(t, 401, func() { a.workerAuth(r, false) })
}
func TestPortkeyConfigMappingAndScope(t *testing.T) {
	a := compatApp()
	r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	r.Header.Set("X-Portkey-Config-Id", "pc-config")
	body := Obj{"model": "ilmu-v3.1"}
	out := a.portkeyConfig(Obj{"workspace": "w", "service_id": "service"}, r, body)
	if str(out["pipeline"]) != "config" || !flag(out["_froth_portkey_client_prompt"]) || body["pipeline"] != nil {
		t.Fatal(out)
	}
	mustFault(t, 403, func() { a.portkeyConfig(Obj{"workspace": "w", "service_id": "other"}, r, body) })
	mustFault(t, 404, func() { a.portkeyConfig(Obj{"workspace": "other"}, r, body) })
	r.Header.Set("X-Portkey-Config", "different")
	mustFault(t, 400, func() { a.portkeyConfig(Obj{"workspace": "w"}, r, body) })
}
func TestPortkeyRenderWireEnvelopeAndScope(t *testing.T) {
	a := compatApp()
	who := Obj{"workspace": "w", "service_id": "service"}
	out := a.portkeyRender(who, "pp-prompt", Obj{"variables": Obj{"team": "Test"}})
	// ServeHTTP unwraps one data layer; the wire must retain data.messages.
	wire, _ := json.Marshal(out["data"])
	if !strings.Contains(string(wire), `"data":{"messages":[{"content":"Hello Test","role":"system"}]}`) {
		t.Fatal(string(wire))
	}
	mustFault(t, 403, func() { a.portkeyRender(Obj{"workspace": "w", "service_id": "other"}, "pp-prompt", Obj{}) })
	mustFault(t, 404, func() { a.portkeyRender(Obj{"workspace": "other"}, "pp-prompt", Obj{}) })
	mustFault(t, 400, func() { a.portkeyRender(who, "pp-prompt", Obj{"variables": "bad"}) })
	mustFault(t, 400, func() { a.portkeyRender(who, "pp-prompt", Obj{"version": "uuid-version"}) })
}
func TestPortkeyMappingAmbiguityAndPaths(t *testing.T) {
	mustFault(t, 404, func() { resolveCompatRecord([]Obj{{"id": "same"}, {"alias": "same"}}, "same") })
	if !workerAIPath("/v1/prompts/pp-id/render") || workerAIPath("/v1/prompts/pp-id/completions") {
		t.Fatal("wrong routing")
	}
}
func TestLegacyKeyImportValidation(t *testing.T) {
	body := Obj{"api_key": "legacy-test-application-key", "expires_days": float64(30)}
	key, days := validateLegacyKeyImport(Obj{"role": "owner"}, body)
	if key != body["api_key"] || days != 30 {
		t.Fatal("incorrect import")
	}
	mustFault(t, 403, func() { validateLegacyKeyImport(Obj{"role": "viewer"}, body) })
	for _, bad := range []Obj{{"api_key": "short"}, {"api_key": "legacy-test-application-key", "expires_days": 0.0}, {"api_key": "legacy-test-application-key", "expires_days": 1.5}} {
		mustFault(t, 400, func() { validateLegacyKeyImport(Obj{"role": "admin"}, bad) })
	}
}

func TestPortkeyRenderThenChatEndToEnd(t *testing.T) {
	t.Setenv("LICENSE_REQUIRED", "false")
	t.Setenv("AI_ONLY_MODE", "true")
	upstreamCalls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		body := Obj{}
		json.NewDecoder(r.Body).Decode(&body)
		if body["model"] != "ilmu-v3.1" || body["_froth_portkey_client_prompt"] != nil {
			t.Error("upstream contract", body)
		}
		messages := arr(body["messages"])
		if len(messages) != 3 || str(obj(messages[0])["content"]) != "Hello YTL" || str(obj(messages[1])["content"]) != "KB Relevant context:\nVPN guide" {
			t.Error("prompt duplicated or reordered", messages)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"answer"}}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`))
	}))
	defer upstream.Close()
	a := compatApp()
	bundle := a.snapshot
	bundle.Expires = seconds() + 60
	bundle.Resources = append(bundle.Resources, Obj{"workspace": "w", "kind": "providers", "data": Obj{"id": "service", "enabled": true, "adapter": "openai", "base_url": upstream.URL + "/v1", "model": "ilmu-v3.1"}})
	a.worker = reviewWorker(t)
	a.worker.bundle = bundle
	a.role = "data-plane"
	a.node = "runtime-a"
	a.client = upstream.Client()
	// config has an attached prompt; legacy chat must use the client's rendered one only.
	render := httptest.NewRequest("POST", "/v1/prompts/pp-prompt/render", strings.NewReader(`{"variables":{}}`))
	render.Header.Set("X-Portkey-Api-Key", "legacy-test-application-key")
	result := httptest.NewRecorder()
	a.ServeHTTP(result, render)
	if result.Code != 200 || upstreamCalls != 0 {
		t.Fatalf("render %d %s", result.Code, result.Body.String())
	}
	rendered := Obj{}
	json.Unmarshal(result.Body.Bytes(), &rendered)
	messages := arr(obj(rendered["data"])["messages"])
	messages = append(messages, Obj{"role": "system", "content": "KB Relevant context:\nVPN guide"}, Obj{"role": "user", "content": "Question"})
	payload, _ := json.Marshal(Obj{"model": "unchanged-source-model", "messages": messages, "stream": false})
	chat := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(string(payload)))
	chat.Header.Set("X-Portkey-Api-Key", "legacy-test-application-key")
	chat.Header.Set("X-Portkey-Config-Id", "pc-config")
	response := httptest.NewRecorder()
	a.ServeHTTP(response, chat)
	if response.Code != 200 || upstreamCalls != 1 {
		t.Fatalf("chat %d %s calls %d", response.Code, response.Body.String(), upstreamCalls)
	}
	out := Obj{}
	json.Unmarshal(response.Body.Bytes(), &out)
	if num(obj(out["usage"])["prompt_tokens"]) != 5 || str(obj(out["frothai"])["trace_id"]) == "" {
		t.Fatal("missing usage/trace", out)
	}
	// A native client cannot forge the internal marker to bypass its attached prompt.
	nativePayload, _ := json.Marshal(Obj{"model": "rag", "_froth_portkey_client_prompt": true, "messages": messages[1:], "stream": false})
	native := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(string(nativePayload)))
	native.Header.Set("Authorization", "Bearer legacy-test-application-key")
	nativeResult := httptest.NewRecorder()
	a.ServeHTTP(nativeResult, native)
	if nativeResult.Code != 200 || upstreamCalls != 2 {
		t.Fatalf("native request failed: %d %s", nativeResult.Code, nativeResult.Body.String())
	}
}
