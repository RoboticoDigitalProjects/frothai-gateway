package main

import (
	"net/http"
	"strings"
)

// Legacy headers authenticate inference only, never control-plane APIs.
func inferenceCredential(r *http.Request) string {
	if strings.HasPrefix(r.URL.Path, "/v1/") {
		if key := r.Header.Get("X-Portkey-Api-Key"); key != "" {
			return key
		}
	}
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}
func portkeyRenderPath(path string) (string, bool) {
	p := strings.Split(strings.Trim(path, "/"), "/")
	if len(p) == 4 && p[0] == "v1" && p[1] == "prompts" && p[2] != "" && p[3] == "render" {
		return p[2], true
	}
	return "", false
}
func workerAIPath(path string) bool {
	_, render := portkeyRenderPath(path)
	return render || path == "/v1/models" || path == "/v1/chat/completions" || path == "/v1/embeddings"
}
func resolveCompatRecord(records []Obj, selector string) Obj {
	matches := []Obj{}
	for _, m := range records {
		source := obj(m["migration_source"])
		if str(m["id"]) == selector || str(m["alias"]) == selector || (str(source["system"]) == "portkey" && str(source["source_id"]) == selector) {
			matches = append(matches, m)
		}
	}
	if len(matches) != 1 {
		fail(404, "No unique imported resource matches this identifier")
	}
	return matches[0]
}
func (a *App) portkeyConfig(who Obj, r *http.Request, body Obj) Obj {
	selector := r.Header.Get("X-Portkey-Config-Id")
	if other := r.Header.Get("X-Portkey-Config"); other != "" {
		if selector != "" && selector != other {
			fail(400, "Conflicting config headers")
		}
		selector = other
	}
	if selector == "" {
		return body
	}
	if strings.HasPrefix(strings.TrimSpace(selector), "{") {
		fail(400, "Inline configs are unsupported; use a registered config ID")
	}
	config := resolveCompatRecord(a.records(str(who["workspace"]), "pipelines"), selector)
	if !flag(config["enabled"]) {
		fail(404, "Selected configuration is disabled")
	}
	if service := str(who["service_id"]); service != "" && service != str(config["provider_id"]) {
		fail(403, "AI key is scoped to another service")
	}
	out := clone(body)
	out["pipeline"] = config["id"]
	// The supplied legacy application renders prompts before sending messages.
	// Do not prepend the config prompt again on that compatibility path.
	out["_froth_portkey_client_prompt"] = true
	return out
}
func (a *App) portkeyRender(who Obj, selector string, body Obj) Obj {
	ws := str(who["workspace"])
	prompt := resolveCompatRecord(a.records(ws, "prompts"), selector)
	if service := str(who["service_id"]); service != "" {
		allowed := str(prompt["owner_service_id"]) == service
		for _, p := range a.records(ws, "pipelines") {
			if flag(p["enabled"]) && str(p["provider_id"]) == service && str(p["prompt_id"]) == str(prompt["id"]) {
				allowed = true
			}
		}
		if !allowed {
			fail(403, "AI key is not allowed to render this prompt")
		}
	}
	if body["version"] != nil {
		version, ok := body["version"].(float64)
		if !ok || version < 1 || version != float64(int(version)) {
			fail(400, "Prompt version must be a positive numeric Froth version")
		}
		if int(version) != num(prompt["version"]) {
			found := false
			for _, value := range arr(prompt["versions"]) {
				old := obj(value)
				if num(old["version"]) == int(version) {
					for k, v := range old {
						prompt[k] = v
					}
					found = true
					break
				}
			}
			if !found {
				fail(404, "Prompt version not found")
			}
		}
	}
	variables := clone(obj(prompt["variables"]))
	if body["variables"] != nil {
		supplied, ok := body["variables"].(map[string]any)
		if !ok {
			fail(400, "variables must be an object")
		}
		for k, v := range supplied {
			variables[k] = v
		}
	}
	return Obj{"data": Obj{"data": Obj{"messages": renderPromptMessages(prompt, variables)}}}
}

func validateLegacyKeyImport(who, body Obj) (string, int) {
	if !platformAdmin(who) {
		fail(403, "Only platform administrators can import application keys")
	}
	key, ok := body["api_key"].(string)
	if !ok || len(key) < 16 || len(key) > 4096 || strings.ContainsAny(key, " \r\n\t") {
		fail(400, "Supply an existing application key of 16–4096 characters without whitespace")
	}
	days := 365
	if body["expires_days"] != nil {
		value, ok := body["expires_days"].(float64)
		if !ok || value < 1 || value > 365 || value != float64(int(value)) {
			fail(400, "Key expiry must be an integer from 1 to 365 days")
		}
		days = int(value)
	}
	return key, days
}
func (a *App) importLegacyKey(who, body Obj) Obj {
	key, days := validateLegacyKeyImport(who, body)
	name := required(body["name"], "Application key name", 200)
	ws := str(who["workspace"])
	service := str(body["service_id"])
	if service != "" && a.record(ws, "providers", service)["id"] == nil {
		fail(400, "Choose an existing AI connection")
	}
	digest := hash(key)
	if a.first("SELECT digest FROM tokens WHERE digest=$1", digest)["digest"] != nil {
		fail(409, "This key is already registered; revoked keys cannot be reimported")
	}
	expires := seconds() + int64(days)*86400
	a.exec("INSERT INTO tokens(digest,user_id,workspace,kind,name,expires,created,service_domain,service_id) VALUES($1,$2,$3,'api',$4,$5,$6,'ai',$7)", digest, who["user_id"], ws, name, expires, seconds(), service)
	a.audit(ws, "key.imported", name)
	return Obj{"status": 201, "data": Obj{"id": digest, "name": name, "expires": expires, "service_id": service, "key_returned": false}}
}
