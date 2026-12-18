package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAIProductRejectsGeneralAPIGatewayEndpoints(t *testing.T) {
	for _, p := range []string{"/api/services", "/api/routes", "/api/upstreams", "/api/flowpolicies", "/api/extensions", "/api/api-playground", "/internal/api-test", "/internal/extensions", "/proxy/backend"} {
		if aiEndpointAllowed(p) {
			t.Fatalf("API gateway endpoint exposed: %s", p)
		}
	}
	for _, p := range []string{"/api/deployment", "/api/providers", "/api/pipelines", "/api/prompts", "/api/guardrails", "/api/events", "/api/keys", "/api/openapi.json", "/v1/chat/completions", "/v1/embeddings", "/internal/sync"} {
		if !aiEndpointAllowed(p) {
			t.Fatalf("AI endpoint blocked: %s", p)
		}
	}
}
func TestGeminiUsesOfficialCompatibilityContract(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.URL.Path != "/v1beta/openai/chat/completions" || r.Header.Get("Authorization") != "Bearer test-gemini-key" {
			t.Errorf("invalid Gemini request contract")
		}
		body := Obj{}
		json.NewDecoder(r.Body).Decode(&body)
		if body["model"] != "gemini-test" || body["stream"] != false {
			t.Error("wrong normalized request")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hello"}}],"usage":{"prompt_tokens":2,"completion_tokens":1}}`))
	}))
	defer server.Close()
	b := reviewBundle()
	b.Credentials = map[string]string{"main:gemini": "test-gemini-key"}
	a := &App{snapshot: b, client: server.Client()}
	out, err := a.callProvider(context.Background(), "main", Obj{"adapter": "gemini", "base_url": server.URL + "/v1beta/openai/", "model": "gemini-test", "secret_ref": "gemini"}, Obj{"messages": []any{Obj{"role": "user", "content": "hello"}}}, "chat")
	if err != nil || !called || !strings.Contains(jsonstr(out), "hello") {
		t.Fatalf("Gemini adapter failed: %v", err)
	}
}
