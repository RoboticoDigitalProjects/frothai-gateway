package main

import (
	"os"
	"strings"
)

func aiOnly() bool { return os.Getenv("AI_ONLY_MODE") == "true" }
func aiEndpointAllowed(path string) bool {
	if strings.HasPrefix(path, "/api/") {
		part := strings.Split(strings.Trim(path, "/"), "/")[1]
		switch part {
		case "license", "deployment", "auth", "me", "company", "companies", "migrations", "providers", "pipelines", "prompts", "guardrails", "keys", "events", "analytics", "plugins", "playground", "nodes", "workers", "branding", "platform-tokens", "service-access", "members", "invitations", "openapi.json", "workspaces":
			return true
		}
		return false
	}
	if strings.HasPrefix(path, "/internal/") {
		return path == "/internal/sync" || path == "/internal/infer"
	}
	if strings.HasPrefix(path, "/proxy") {
		return false
	}
	return true
}
func (a *App) seedAI(ws string) {
	a.save(ws, "prompts", Obj{"id": uid("pmt_"), "name": "Helpful assistant", "version": 1, "template": "You are the assistant for {{team}}. Be clear and concise.", "variables": Obj{"team": "your team"}, "versions": []any{}})
	for _, g := range []Obj{{"name": "Injection phrase filter", "plugin": "injection", "stage": "input", "action": "block", "enabled": true}, {"name": "Email redaction", "plugin": "email", "stage": "input", "action": "redact", "enabled": true}, {"name": "Output secret marker", "plugin": "secret", "stage": "output", "action": "block", "enabled": true}} {
		g["id"] = uid("grd_")
		a.save(ws, "guardrails", g)
	}
}
