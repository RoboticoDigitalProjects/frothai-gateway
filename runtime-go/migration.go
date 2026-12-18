package main

import (
	"net/http"
	"strings"
)

func validatePromptMessages(v any) []any {
	if v == nil {
		return nil
	}
	messages, ok := v.([]any)
	if !ok || len(messages) < 1 || len(messages) > 100 {
		fail(400, "Prompt messages must contain 1–100 text messages")
	}
	total := 0
	for _, v := range messages {
		m := obj(v)
		role := str(m["role"])
		text, ok := m["content"].(string)
		if !ok || (role != "system" && role != "user" && role != "assistant") {
			fail(400, "Prompt messages must use text system/user/assistant roles")
		}
		total += len(text)
	}
	if total > 200000 {
		fail(400, "Prompt messages exceed 200000 bytes")
	}
	return messages
}
func renderPromptMessages(prompt, values Obj) []any {
	messages := arr(prompt["messages"])
	if len(messages) == 0 {
		messages = []any{Obj{"role": "system", "content": str(prompt["template"])}}
	}
	out := []any{}
	for _, v := range messages {
		m := clone(obj(v))
		text := str(m["content"])
		for k, v := range values {
			text = replacePromptVariable(text, k, str(v))
		}
		if unresolvedPromptVariable(text) {
			fail(400, "Missing prompt variable")
		}
		m["content"] = text
		out = append(out, m)
	}
	return out
}
func (a *App) migrationAPI(r *http.Request, who Obj) (Obj, bool) {
	if r.URL.Path != "/api/migrations" {
		return nil, false
	}
	requireCompanyAdmin(who)
	if r.Method != "GET" {
		fail(405, "Migration reports are read-only")
	}
	items := a.records(str(who["workspace"]), "migrations")
	return Obj{"data": Obj{"items": items}}, true
}
func (a *App) checkMigrationActivation(ws string, d, old, b Obj, kind string) {
	if !flag(d["enabled"]) {
		return
	}
	if flag(old["migration_model_required"]) && str(d["model"]) != "MODEL_REQUIRED" && str(d["model"]) != "" {
		d["migration_blockers"] = []any{}
		d["migration_model_required"] = false
	} else if len(arr(old["migration_blockers"])) > 0 {
		fail(400, "Migration has unresolved behavior blockers; review the migration report before activation")
	}
	if kind == "providers" && flag(old["migration_requires_credential"]) && !flag(old["has_secret"]) && str(b["api_key"]) == "" {
		fail(400, "The inventory omitted this connection's credential; enter its provider API key before enabling")
	}
	if kind == "pipelines" && old["migration_source"] != nil {
		p := a.record(ws, "providers", str(d["provider_id"]))
		if !flag(p["enabled"]) {
			fail(400, "Enable and verify the migrated connection before activating this config")
		}
	}
}

func replacePromptVariable(text, key, value string) string {
	return strings.ReplaceAll(text, "{{"+key+"}}", value)
}
func unresolvedPromptVariable(text string) bool { return strings.Contains(text, "{{") }
