package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

type Obj = map[string]any
type fault struct {
	code      int
	message   string
	traceID   string
	requestID string
}

func (f fault) Error() string { return f.message }
func fail(code int, s string) { panic(fault{code: code, message: s}) }
func str(x any) string {
	if x == nil {
		return ""
	}
	if s, ok := x.(string); ok {
		return s
	}
	return fmt.Sprint(x)
}
func num(x any) int {
	switch v := x.(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	case int32:
		return int(v)
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	case string:
		n, _ := strconv.Atoi(v)
		return n
	}
	return 0
}
func flag(x any) bool { b, _ := x.(bool); return b }
func obj(x any) Obj {
	m, _ := x.(map[string]any)
	if m == nil {
		return Obj{}
	}
	return m
}
func arr(x any) []any {
	if objects, ok := x.([]Obj); ok {
		values := make([]any, len(objects))
		for i, v := range objects {
			values[i] = v
		}
		return values
	}
	a, _ := x.([]any)
	if a == nil {
		return []any{}
	}
	return a
}
func stringArray(x any) []string {
	a := []string{}
	for _, v := range arr(x) {
		a = append(a, str(v))
	}
	return a
}
func clone(m Obj) Obj { b, _ := json.Marshal(m); n := Obj{}; _ = json.Unmarshal(b, &n); return n }
func uid(p string) string {
	b := make([]byte, 24)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return p + hex.EncodeToString(b)
}
func hash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func jsonstr(x any) string {
	b, e := json.Marshal(x)
	if e != nil {
		panic(e)
	}
	return string(b)
}
func required(x any, name string, max int) string {
	s := strings.TrimSpace(str(x))
	if s == "" || len(s) > max {
		fail(400, fmt.Sprintf("%s is required (maximum %d bytes)", name, max))
	}
	return s
}
func fallback(x any, d string) string {
	if s := str(x); s != "" {
		return s
	}
	return d
}
func seconds() int64 { return time.Now().Unix() }

type App struct {
	requestRecorded                                                 bool
	auditChanges                                                    []string
	managementMethod, managementPath, sourceIP, managementRequestID string
	principal                                                       Obj
	db                                                              *pgxpool.Pool
	tx                                                              pgx.Tx
	requestCtx                                                      context.Context
	flowTrail                                                       []Obj
	serviceDomain                                                   string
	draining                                                        *atomic.Bool
	node, base, secret, master                                      string
	client                                                          *http.Client
	role                                                            string
	worker                                                          *WorkerState
	snapshot                                                        *Bundle
	nodeTokens                                                      map[string]string
}

func (a *App) exec(q string, args ...any) {
	if _, e := a.queryExec(q, args...); e != nil {
		panic(e)
	}
}
func (a *App) rows(q string, args ...any) []Obj {
	rows, e := a.queryRows(q, args...)
	if e != nil {
		panic(e)
	}
	defer rows.Close()
	out := []Obj{}
	for rows.Next() {
		v, e := rows.Values()
		if e != nil {
			panic(e)
		}
		m := Obj{}
		for i, f := range rows.FieldDescriptions() {
			m[string(f.Name)] = v[i]
		}
		out = append(out, m)
	}
	if e := rows.Err(); e != nil {
		panic(e)
	}
	return out
}
func (a *App) first(q string, args ...any) Obj {
	r := a.rows(q, args...)
	if len(r) > 0 {
		return r[0]
	}
	return Obj{}
}
func (a *App) records(ws, kind string) []Obj {
	if a.snapshot != nil {
		return a.snapshot.records(ws, kind)
	}
	out := []Obj{}
	for _, r := range a.rows("SELECT data FROM resources WHERE workspace=$1 AND kind=$2 ORDER BY id", ws, kind) {
		m := Obj{}
		if e := json.Unmarshal([]byte(str(r["data"])), &m); e != nil {
			panic(e)
		}
		if a.resourceVisible(ws, kind, m) {
			out = append(out, m)
		}
	}
	return out
}
func (a *App) record(ws, kind, id string) Obj {
	if a.snapshot != nil {
		return a.snapshot.record(ws, kind, id)
	}
	r := a.first("SELECT data FROM resources WHERE workspace=$1 AND kind=$2 AND id=$3", ws, kind, id)
	m := Obj{}
	if r["data"] != nil {
		_ = json.Unmarshal([]byte(str(r["data"])), &m)
	}
	if !a.resourceVisible(ws, kind, m) {
		return Obj{}
	}
	return m
}
func (a *App) save(ws, kind string, m Obj) {
	if a.principal != nil {
		previous := a.record(ws, kind, str(m["id"]))
		a.auditChanges = []string{}
		for k, v := range m {
			if k == "secret_ref" || k == "versions" || k == "api_key" {
				continue
			}
			if jsonstr(previous[k]) != jsonstr(v) {
				a.auditChanges = append(a.auditChanges, k)
			}
		}
		sort.Strings(a.auditChanges)
	}
	a.exec("INSERT INTO resources(id,workspace,kind,data) VALUES($1,$2,$3,$4) ON CONFLICT(id) DO UPDATE SET data=EXCLUDED.data WHERE resources.workspace=EXCLUDED.workspace AND resources.kind=EXCLUDED.kind", m["id"], ws, kind, jsonstr(m))
}
func (a *App) audit(ws, action, entity string) {
	actor := "system"
	if a.principal != nil {
		actor = str(a.first("SELECT email FROM users WHERE id=$1", a.principal["user_id"])["email"])
	}
	m := Obj{"actor_id": obj(a.principal)["user_id"], "actor_type": fallback(obj(a.principal)["kind"], "system"), "actor_role": obj(a.principal)["role"], "source_ip": a.sourceIP, "request_id": a.managementRequestID, "method": a.managementMethod, "path": a.managementPath, "changed_fields": a.auditChanges, "actor": actor, "id": uid("evt_"), "type": "audit", "action": action, "entity": entity, "node": a.node, "created": seconds()}
	a.exec("INSERT INTO events VALUES($1,$2,$3,$4)", m["id"], ws, m["created"], jsonstr(m))
}
func (a *App) event(ws string, m Obj) {
	a.requestRecorded = true
	if len(a.flowTrail) > 0 {
		trail := append([]any{}, toAny(a.flowTrail)...)
		m["timeline"] = append(trail, arr(m["timeline"])...)
	}
	if m["service_type"] == nil {
		d := a.serviceDomain
		if d == "" {
			d = "ai"
		}
		m["service_type"] = d
	}
	m["type"] = "request"
	m["created"] = seconds()
	if a.worker != nil {
		a.worker.enqueue(ws, m)
		return
	}
	a.exec("INSERT INTO events VALUES($1,$2,$3,$4)", m["id"], ws, m["created"], jsonstr(m))
}
func (a *App) token(user, ws, kind, name string) string {
	p := "froth_session_"
	ttl := int64(43200)
	if kind == "api" {
		p = "froth_ai_"
		ttl = 31536000
	}
	raw := uid(p)
	a.exec("INSERT INTO tokens(digest,user_id,workspace,kind,name,expires,created) VALUES($1,$2,$3,$4,$5,$6,$7)", hash(raw), user, ws, kind, name, seconds()+ttl, seconds())
	return raw
}
func (a *App) auth(r *http.Request, admin bool) Obj {
	if a.snapshot != nil {
		return a.workerAuth(r, admin)
	}
	raw := inferenceCredential(r)
	if raw == "" {
		if cookie, e := r.Cookie("frothai_ai_session"); e == nil {
			raw = cookie.Value
		}
	}
	t := a.first("SELECT * FROM tokens WHERE digest=$1 AND expires>$2", hash(raw), seconds())
	if t["user_id"] == nil {
		fail(401, "Sign in or supply a valid API key")
	}
	if admin && str(t["kind"]) != "session" && str(t["kind"]) != "platform" {
		fail(403, "A portal session is required")
	}
	ws := fallback(r.Header.Get("X-Workspace-ID"), str(t["workspace"]))
	if singleCompany() {
		scope := a.companyScope()
		if override := r.Header.Get("X-Workspace-ID"); override != "" && override != scope {
			fail(403, "Workspace switching is not enabled")
		}
		ws = scope
	}
	if str(t["kind"]) == "api" && ws != str(t["workspace"]) {
		fail(403, "API key belongs to another workspace")
	}
	scope := a.membership(str(t["user_id"]), ws)
	if scope["company_id"] == nil {
		fail(403, "Workspace access denied")
	}
	t["workspace"] = ws
	t["company_id"] = scope["company_id"]
	t["role"] = scope["role"]
	if admin && r.Method != "GET" && str(scope["role"]) == "viewer" && r.URL.Path != "/api/auth/logout" && r.URL.Path != "/api/invitations/accept" && !strings.HasPrefix(r.URL.Path, "/api/platform-tokens") && !strings.HasPrefix(r.URL.Path, "/api/auth/mfa") {
		fail(403, "Read-only workspace access")
	}
	return t
}
func public(m Obj) Obj { n := clone(m); delete(n, "secret_ref"); delete(n, "api_key"); return n }
func (a *App) seed(ws string) {
	if aiOnly() && os.Getenv("TEMP_MODE") != "true" {
		a.seedAI(ws)
		return
	}
	p := Obj{"id": uid("prv_"), "name": "Sandbox · synthetic", "adapter": "openai", "base_url": "http://fixture:8080/v1", "model": "sandbox-chat", "synthetic": true, "has_secret": false, "enabled": true}
	a.save(ws, "providers", p)
	prompt := Obj{"id": uid("pmt_"), "name": "Workspace assistant", "version": 1, "template": "You are the assistant for {{team}}. Be clear and concise.", "variables": Obj{"team": "your team"}, "versions": []any{}}
	a.save(ws, "prompts", prompt)
	guards := []any{}
	for _, g := range []Obj{{"name": "Injection phrase filter", "plugin": "injection", "stage": "input", "action": "block", "enabled": true}, {"name": "Email privacy", "plugin": "email", "stage": "input", "action": "redact", "enabled": true}, {"name": "Output secret marker", "plugin": "secret", "stage": "output", "action": "block", "enabled": true}} {
		g["id"] = uid("grd_")
		a.save(ws, "guardrails", g)
		guards = append(guards, g["id"])
	}
	a.save(ws, "pipelines", Obj{"id": uid("pipe_"), "name": "Sandbox assistant", "alias": "sandbox", "provider_id": p["id"], "fallback_id": "", "prompt_id": prompt["id"], "prompt_version": 1, "guardrail_ids": guards, "cache_enabled": false, "cache_ttl": 300, "rpm": 60, "enabled": true, "revision": 1})
}
func (a *App) safeProvider(p Obj) {
	u, e := url.Parse(str(p["base_url"]))
	if e != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		fail(400, "Use an http(s) provider URL without credentials, query or fragment")
	}
	if ad := str(p["adapter"]); ad != "openai" && ad != "anthropic" && ad != "ollama" && ad != "gemini" {
		fail(400, "Adapter must be openai, anthropic, gemini or ollama")
	}
	p["base_url"] = strings.TrimRight(str(p["base_url"]), "/")
}
func (a *App) credential(ws, id string) string {
	if a.snapshot != nil {
		return a.snapshot.Credentials[ws+":"+id]
	}
	if id == "" {
		return ""
	}
	return str(a.first("SELECT pgp_sym_decrypt(decode(ciphertext,'base64'),$1) AS secret FROM secrets WHERE workspace=$2 AND id=$3", a.master, ws, id)["secret"])
}

var emailRE = regexp.MustCompile(`(?i)\b[A-Z0-9._%+\-]+@[A-Z0-9.\-]+\.[A-Z]{2,}\b`)
var injectionRE = regexp.MustCompile(`(?is)(ignore|bypass|override|disregard).{0,40}(instructions|system|rules|policy)|jailbreak|steal credentials`)

func (a *App) checks(ws, stage, text string, ids []string, trail *[]Obj) (string, bool) {
	out := text
	for _, id := range ids {
		g := a.record(ws, "guardrails", id)
		if str(g["stage"]) != stage {
			continue
		}
		if !flag(g["enabled"]) {
			*trail = append(*trail, Obj{"stage": stage, "check": g["name"], "outcome": "disabled"})
			continue
		}
		matched := false
		switch str(g["plugin"]) {
		case "injection":
			matched = injectionRE.MatchString(out)
		case "email":
			matched = emailRE.MatchString(out)
		case "secret":
			matched = strings.Contains(out, "SECRET_")
		case "contains":
			matched = strings.Contains(strings.ToLower(out), strings.ToLower(str(g["pattern"])))
		case "length":
			matched = len([]rune(out)) > num(g["max_chars"])
		default:
			var known bool
			matched, known = extendedGuard(g, out)
			if !known {
				fail(400, "Unknown guardrail plugin")
			}
		}
		action := str(g["action"])
		outcome := "passed"
		if matched {
			switch action {
			case "redact":
				outcome = "redacted"
				switch str(g["plugin"]) {
				case "regex":
					out = regexp.MustCompile(str(g["pattern"])).ReplaceAllString(out, "[REDACTED]")
				case "email":
					out = emailRE.ReplaceAllString(out, "[REDACTED]")
				case "contains":
					re := regexp.MustCompile("(?i)" + regexp.QuoteMeta(str(g["pattern"])))
					out = re.ReplaceAllString(out, "[REDACTED]")
				default:
					out = "[REDACTED]"
				}
			case "observe":
				outcome = "observed"
			default:
				outcome = "blocked"
			}
		}
		*trail = append(*trail, Obj{"stage": stage, "check": g["name"], "outcome": outcome})
		if outcome == "blocked" {
			return out, true
		}
	}
	return out, false
}
func (a *App) callProvider(ctx context.Context, ws string, p, b Obj, operation string) (Obj, error) {
	a.safeProvider(p)
	payload := clone(b)
	payload["model"] = p["model"]
	payload["stream"] = false
	for _, k := range []string{"pipeline", "variables", "prompt_id", "node", "_froth_portkey_client_prompt"} {
		delete(payload, k)
	}
	path := "/chat/completions"
	if operation == "embeddings" {
		path = "/embeddings"
		delete(payload, "stream")
		delete(payload, "messages")
	}
	adapter := str(p["adapter"])
	key := a.credential(ws, str(p["secret_ref"]))
	headers := http.Header{}
	if adapter == "anthropic" {
		if operation == "embeddings" {
			return nil, errors.New("Anthropic embeddings unsupported")
		}
		headers.Set("x-api-key", key)
		headers.Set("anthropic-version", "2023-06-01")
		messages := []any{}
		systems := []string{}
		for _, v := range arr(payload["messages"]) {
			m := obj(v)
			if str(m["role"]) == "system" {
				systems = append(systems, str(m["content"]))
			} else {
				messages = append(messages, m)
			}
		}
		payload["system"] = strings.Join(systems, "\n")
		payload["messages"] = messages
		if num(payload["max_tokens"]) == 0 {
			payload["max_tokens"] = 1024
		}
		path = "/messages"
	} else {
		if key != "" {
			headers.Set("Authorization", "Bearer "+key)
		}
		if adapter == "ollama" {
			if operation == "embeddings" {
				return nil, errors.New("Use Ollama /v1 via compatible adapter for embeddings")
			}
			path = "/api/chat"
		}
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, str(p["base_url"])+path, strings.NewReader(jsonstr(payload)))
	if e != nil {
		return nil, e
	}
	req.Header = headers
	req.Header.Set("Content-Type", "application/json")
	resp, e := a.client.Do(req)
	if e != nil {
		return nil, e
	}
	defer resp.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
	if e != nil {
		return nil, e
	}
	if len(raw) > 2*1024*1024 {
		return nil, errors.New("provider response exceeded 2 MiB")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, providerHTTPError(resp.StatusCode)
	}
	out := Obj{}
	if e = json.Unmarshal(raw, &out); e != nil {
		return nil, errors.New("provider returned invalid JSON")
	}
	if operation == "embeddings" {
		return out, nil
	}
	if adapter == "anthropic" {
		text := ""
		for _, v := range arr(out["content"]) {
			c := obj(v)
			if str(c["type"]) == "text" {
				text += str(c["text"])
			}
		}
		usage := obj(out["usage"])
		out = Obj{"id": fallback(out["id"], uid("chat_")), "object": "chat.completion", "model": p["model"], "choices": []any{Obj{"index": 0, "message": Obj{"role": "assistant", "content": text}, "finish_reason": "stop"}}, "usage": Obj{"prompt_tokens": num(usage["input_tokens"]), "completion_tokens": num(usage["output_tokens"])}}
	} else if adapter == "ollama" {
		out = Obj{"id": uid("chat_"), "object": "chat.completion", "model": p["model"], "choices": []any{Obj{"index": 0, "message": out["message"], "finish_reason": "stop"}}, "usage": Obj{"prompt_tokens": num(out["prompt_eval_count"]), "completion_tokens": num(out["eval_count"])}}
	}
	return out, nil
}

func costEstimate(provider, usage Obj, cache string, attempted bool) Obj {
	event := Obj{"cost_status": "not_configured"}
	usageKnown := usage["prompt_tokens"] != nil && usage["completion_tokens"] != nil
	inTokens, outTokens := num(usage["prompt_tokens"]), num(usage["completion_tokens"])
	if flag(provider["synthetic"]) || cache == "hit" || !attempted {
		event["estimated_cost_usd"] = 0
		event["cost_status"] = "no_upstream_charge"
	} else if !usageKnown {
		event["cost_status"] = "usage_unavailable"
	} else if flag(provider["pricing_enabled"]) {
		inputRate, _ := strconv.ParseFloat(str(provider["input_usd_per_million"]), 64)
		outputRate, _ := strconv.ParseFloat(str(provider["output_usd_per_million"]), 64)
		event["estimated_cost_usd"] = (float64(inTokens)*inputRate + float64(outTokens)*outputRate) / 1000000
		event["cost_status"] = "estimated"
		event["pricing_snapshot"] = Obj{"input_usd_per_million": inputRate, "output_usd_per_million": outputRate, "currency": "USD"}
	}
	return event
}
func (a *App) infer(ctx context.Context, ws string, b Obj, operation, node, keyid string) Obj {
	if b["tools"] != nil || b["tool_choice"] != nil {
		fail(400, "Tool calling is not implemented in this text-only POC")
	}
	start := time.Now()
	trail := []Obj{}
	spans := []Obj{}
	span := func(name string, at time.Time, outcome string, extra Obj) {
		m := Obj{"name": name, "offset_ms": float64(at.Sub(start).Microseconds()) / 1000, "duration_ms": float64(time.Since(at).Microseconds()) / 1000, "outcome": outcome}
		for k, v := range extra {
			m[k] = v
		}
		spans = append(spans, m)
	}
	phase := start
	rid := uid("req_")
	traceID := uid("")
	p := Obj{}
	provider := Obj{}
	failureMessage := ""
	recorded := false
	recordedEvent := Obj{}
	usage := Obj{}
	providerAttempted := false
	partialCost := false
	record := func(status int, tokens int, cache string) {
		if recorded {
			return
		}
		recorded = true
		inTokens, outTokens := num(usage["prompt_tokens"]), num(usage["completion_tokens"])
		usageKnown := usage["prompt_tokens"] != nil && usage["completion_tokens"] != nil
		if usageKnown {
			tokens = inTokens + outTokens
		}
		event := Obj{"id": rid, "trace_id": traceID, "node": node, "pipeline": p["alias"], "service_id": p["provider_id"], "service_type": "ai", "revision": p["revision"], "provider": provider["name"], "model": provider["model"], "status": status, "duration_ms": float64(time.Since(start).Microseconds()) / 1000, "tokens": tokens, "usage_source": "provider_reported", "timeline": trail, "spans": spans, "operation": operation, "cache": cache, "synthetic": flag(provider["synthetic"]), "key_label": "key_" + hash(keyid)[:10], "usage_known": usageKnown, "cost_status": "not_configured", "cost_partial": partialCost, "generation": generationSettings(b)}
		if operation == "chat" {
			event["generation"] = generationSettings(applyGeneration(b, p))
		}
		if usageKnown {
			event["input_tokens"] = inTokens
			event["output_tokens"] = outTokens
		}
		if cache == "hit" {
			event["usage_source"] = "cached_response"
		}
		if failureMessage != "" {
			event["error_message"] = failureMessage
			event["error_code"] = "AI_REQUEST_REJECTED"
		}
		for k, v := range costEstimate(provider, usage, cache, providerAttempted) {
			event[k] = v
		}
		recordedEvent = event
		a.event(ws, event)
	}
	defer func() {
		if v := recover(); v != nil {
			code := 500
			if f, ok := v.(fault); ok {
				code = f.code
				failureMessage = f.message
			}
			span("Request rejected", phase, "error", nil)
			record(code, 0, "miss")
			if f, ok := v.(fault); ok {
				f.traceID = traceID
				f.requestID = rid
				panic(f)
			}
			panic(v)
		}
	}()
	selector := fallback(b["pipeline"], fallback(b["model"], "sandbox"))
	for _, v := range a.records(ws, "pipelines") {
		if str(v["alias"]) == selector || str(v["id"]) == selector {
			p = v
			break
		}
	}
	if p["id"] == nil || !flag(p["enabled"]) {
		fail(404, "No enabled pipeline matches this model alias")
	}
	rpm := num(p["rpm"])
	if p["rpm"] == nil {
		rpm = 60
	}
	if rpm > 0 {
		qid := fmt.Sprintf("%s:%s:%s:%d", ws, keyid, p["id"], seconds()/60)
		if a.quota(qid) > rpm {
			fail(429, "Pipeline request limit reached for this minute")
		}
	}
	trail = append(trail, Obj{"stage": "routing", "outcome": "selected", "node": node, "pipeline": p["alias"], "revision": p["revision"]})
	if key := a.snapshotToken(keyid); key["service_id"] != nil && str(key["service_id"]) != "" && str(key["service_id"]) != str(p["provider_id"]) {
		fail(403, "AI key is scoped to another service")
	}
	provider = a.record(ws, "providers", selectAITarget(p))
	if provider["id"] == nil || !flag(provider["enabled"]) {
		fail(400, "Selected provider is missing or disabled")
	}
	trail = append(trail, Obj{"stage": "target", "outcome": "selected", "strategy": fallback(p["strategy"], "single"), "provider": provider["name"]})
	span("Route & quota", phase, "selected", Obj{"node": node, "pipeline": p["alias"]})
	phase = time.Now()
	req := clone(b)
	if operation == "chat" {
		req = applyGeneration(b, p)
	}
	stream := flag(b["stream"])
	if b["stream"] == nil {
		stream = flag(p["default_stream"])
	}
	ids := stringArray(p["guardrail_ids"])
	blocked := false
	if operation == "chat" {
		messages := arr(b["messages"])
		if len(messages) == 0 || len(messages) > 100 {
			fail(400, "messages must be a non-empty array of up to 100 text messages")
		}
		for _, v := range messages {
			m := obj(v)
			_, textOK := m["content"].(string)
			role := str(m["role"])
			if !textOK || (role != "user" && role != "system" && role != "assistant") {
				fail(400, "Only text system/user/assistant messages are supported")
			}
		}
		if id := str(p["prompt_id"]); id != "" && !flag(b["_froth_portkey_client_prompt"]) {
			prompt := a.record(ws, "prompts", id)
			pin := num(p["prompt_version"])
			if pin > 0 && pin != num(prompt["version"]) {
				found := false
				for _, v := range arr(prompt["versions"]) {
					old := obj(v)
					if num(old["version"]) == pin {
						for k, val := range old {
							prompt[k] = val
						}
						found = true
						break
					}
				}
				if !found {
					fail(400, "Pinned prompt version is unavailable")
				}
			}
			vars := clone(obj(prompt["variables"]))
			if b["variables"] != nil {
				if _, ok := b["variables"].(map[string]any); !ok {
					fail(400, "variables must be an object")
				}
				for k, v := range obj(b["variables"]) {
					vars[k] = v
				}
			}
			messages = append(renderPromptMessages(prompt, vars), messages...)
			trail = append(trail, Obj{"stage": "prompt", "outcome": "rendered", "prompt": prompt["name"], "version": prompt["version"]})
		}
		for _, v := range messages {
			m := obj(v)
			text, denied := a.checks(ws, "input", str(m["content"]), ids, &trail)
			m["content"] = text
			blocked = blocked || denied
		}
		req["messages"] = messages
	} else {
		if stream {
			fail(400, "Embedding streaming is unsupported")
		}
		switch input := b["input"].(type) {
		case string:
			out, denied := a.checks(ws, "input", input, ids, &trail)
			req["input"] = out
			blocked = denied
		case []any:
			if len(input) == 0 {
				fail(400, "input must not be empty")
			}
			values := []any{}
			for _, v := range input {
				s, ok := v.(string)
				if !ok {
					fail(400, "Embedding inputs must be text")
				}
				out, denied := a.checks(ws, "input", s, ids, &trail)
				values = append(values, out)
				blocked = blocked || denied
			}
			req["input"] = values
		default:
			fail(400, "input must be text or an array of text")
		}
	}
	span("Prompt & input policies", phase, map[bool]string{true: "blocked", false: "completed"}[blocked], nil)
	phase = time.Now()
	if blocked {
		failureMessage = "Input guardrail blocked the request"
		record(403, 0, "miss")
		return Obj{"status": 403, "data": Obj{"error": Obj{"message": "Input guardrail blocked the request", "type": "guardrail_blocked"}, "request_id": rid, "trace_id": traceID}}
	}
	cacheKey := hash(jsonstr(Obj{"workspace": ws, "operation": operation, "pipeline": p, "provider": provider, "policies": a.policyVersions(ws, ids), "request": req}))
	out := Obj{}
	hit := false
	usedFallback := false
	if flag(p["cache_enabled"]) {
		c := a.cacheGet(ws, cacheKey)
		if c["data"] != nil {
			_ = json.Unmarshal([]byte(str(c["data"])), &out)
			hit = true
			trail = append(trail, Obj{"stage": "cache", "outcome": "hit"})
		}
	}
	span("Cache lookup", phase, map[bool]string{true: "hit", false: "miss"}[hit], nil)
	phase = time.Now()
	if !hit {
		var e error
		providerAttempted = true
		out, e = a.configuredCall(ctx, ws, provider, req, p, operation, &trail)
		for _, attempt := range trail {
			if str(attempt["stage"]) == "attempt" && num(attempt["attempt"]) > 1 {
				partialCost = true
			}
		}
		span("Primary provider", phase, map[bool]string{true: "error", false: "completed"}[e != nil], Obj{"provider": provider["name"], "model": provider["model"]})
		phase = time.Now()
		if e != nil && safeFallback(e) && str(p["fallback_id"]) != "" {
			fb := a.record(ws, "providers", str(p["fallback_id"]))
			if fb["id"] != nil && flag(fb["enabled"]) {
				trail = append(trail, Obj{"stage": "fallback", "outcome": "attempted", "provider": fb["name"]})
				partialCost = true
				out, e = a.configuredCall(ctx, ws, fb, req, p, operation, &trail)
				span("Fallback provider", phase, map[bool]string{true: "error", false: "completed"}[e != nil], Obj{"provider": fb["name"], "model": fb["model"]})
				phase = time.Now()
				if e == nil {
					provider = fb
					usedFallback = true
				}
			}
		}
		if e != nil {
			trail = append(trail, Obj{"stage": "provider", "outcome": "errored"})
			record(502, 0, "miss")
			return Obj{"status": 502, "data": Obj{"error": Obj{"message": "Upstream failed, returned unsupported data or timed out", "type": "upstream_error"}, "request_id": rid, "trace_id": traceID}}
		}
		trail = append(trail, Obj{"stage": "provider", "outcome": "completed", "provider": provider["name"], "adapter": provider["adapter"]})
	}
	usage = obj(out["usage"])
	if operation == "embeddings" && usage["prompt_tokens"] != nil {
		usage["completion_tokens"] = 0
	}
	if operation == "chat" {
		choices := arr(out["choices"])
		if len(choices) == 0 {
			fail(502, "Provider response has no supported text choice")
		}
		message := obj(obj(choices[0])["message"])
		text, ok := message["content"].(string)
		if !ok {
			fail(502, "Provider response has no supported text content")
		}
		filtered, denied := a.checks(ws, "output", text, ids, &trail)
		if denied {
			span("Output policies", phase, "blocked", nil)
			record(403, 0, "miss")
			return Obj{"status": 403, "data": Obj{"error": Obj{"message": "Output guardrail blocked the response", "type": "guardrail_blocked"}, "request_id": rid, "trace_id": traceID}}
		}
		message["content"] = filtered
	}
	span("Output validation", phase, "completed", nil)
	phase = time.Now()
	if flag(p["cache_enabled"]) && !hit && !usedFallback {
		ttl := num(p["cache_ttl"])
		if ttl == 0 {
			ttl = 300
		}
		a.cachePut(ws, cacheKey, ttl, out)
	}
	cache := "miss"
	if hit {
		cache = "hit"
	}
	record(200, num(usage["prompt_tokens"])+num(usage["completion_tokens"]), cache)
	out["frothai"] = Obj{"request_id": rid, "trace_id": traceID, "spans": spans, "node": node, "pipeline": p["alias"], "revision": p["revision"], "cache": cache, "synthetic": flag(provider["synthetic"]), "stream_mode": "validated-buffered", "timeline": trail, "estimated_cost_usd": recordedEvent["estimated_cost_usd"], "cost_status": recordedEvent["cost_status"], "cost_partial": recordedEvent["cost_partial"]}
	return Obj{"status": 200, "data": out, "stream": stream}
}
func (a *App) runInference(ctx context.Context, who, b Obj, operation, target string) Obj {
	if a.worker != nil {
		if target != "" && target != "auto" && target != a.node {
			fail(503, "Requested node is unavailable on this worker")
		}
		return a.infer(ctx, str(who["workspace"]), b, operation, a.node, fallback(who["digest"], "playground"))
	}
	if a.role == "control-plane" {
		return a.forwardInference(ctx, who, b, operation, target)
	}
	nodes := a.rows("SELECT * FROM nodes WHERE enabled=TRUE AND heartbeat>$1 ORDER BY id", seconds()-workerHeartbeatWindowSeconds)
	if len(nodes) == 0 {
		fail(503, "No healthy runtime nodes")
	}
	picked := Obj{}
	if target != "" && target != "auto" {
		for _, n := range nodes {
			if str(n["id"]) == target {
				picked = n
			}
		}
		if picked["id"] == nil {
			fail(503, "Requested node is unavailable")
		}
	} else {
		var random [1]byte
		if _, e := rand.Read(random[:]); e != nil {
			panic(e)
		}
		picked = nodes[int(random[0])%len(nodes)]
	}
	if str(picked["id"]) == a.node {
		return a.infer(ctx, str(who["workspace"]), b, operation, a.node, fallback(who["digest"], "playground"))
	}
	payload := Obj{"workspace": who["workspace"], "request": b, "operation": operation, "key_id": fallback(who["digest"], "playground")}
	req, e := http.NewRequestWithContext(ctx, "POST", str(picked["url"])+"/internal/infer", strings.NewReader(jsonstr(payload)))
	if e != nil {
		fail(503, "Invalid peer configuration")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Node-Token", a.secret)
	resp, e := a.client.Do(req)
	if e != nil {
		fail(503, "Selected runtime node is unavailable")
	}
	defer resp.Body.Close()
	out := Obj{}
	if resp.StatusCode != 200 {
		peerError := Obj{}
		if json.NewDecoder(io.LimitReader(resp.Body, 3*1024*1024)).Decode(&peerError) == nil && resp.StatusCode >= 400 && resp.StatusCode < 500 {
			panic(fault{code: resp.StatusCode, message: fallback(obj(peerError["error"])["message"], "Runtime request rejected"), traceID: resp.Header.Get("X-Plac-Trace-ID"), requestID: resp.Header.Get("X-Plac-Request-ID")})
		}
		fail(503, "Selected runtime node failed")
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 3*1024*1024)).Decode(&out) != nil {
		fail(503, "Invalid peer response")
	}
	return out
}
func (a *App) dispatch(r *http.Request, b Obj) Obj {
	path := strings.TrimRight(r.URL.Path, "/")
	method := r.Method
	if path == "/health" {
		return Obj{"data": Obj{"status": "ok", "product": "FrothAI Gateway", "runtime": "Go / net/http", "node": a.node, "version": "0.3.0", "role": a.role}}
	}
	if path == "/ready" {
		return a.readiness(r.Context())
	}
	if path == "/internal/extensions" && method == "POST" && a.role == "control-plane" {
		return a.extensionBroker(r, b)
	}
	if strings.HasPrefix(path, "/internal/") && a.role == "control-plane" {
		return a.controlInternal(r, b)
	}
	if a.role == "control-plane" && strings.HasPrefix(path, "/v1/") {
		fail(404, "Use the data-plane endpoint")
	}
	if a.worker != nil && strings.HasPrefix(path, "/api/") {
		fail(404, "Management APIs are available on the control plane")
	}
	if path == "/internal/api-test" && method == "POST" {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Node-Token")), []byte(a.secret)) != 1 {
			fail(403, "Node authentication required")
		}
		return Obj{"data": a.performAPITest(r.Context(), str(b["workspace"]), obj(b["request"]))}
	}
	if path == "/internal/infer" && method == "POST" {
		if a.worker != nil && a.worker.domain == "api" {
			fail(403, "API workers cannot run AI inference")
		}
		provided := r.Header.Get("X-Node-Token")
		if subtle.ConstantTimeCompare([]byte(provided), []byte(a.secret)) != 1 {
			fail(403, "Node authentication required")
		}
		return Obj{"data": a.infer(r.Context(), str(b["workspace"]), obj(b["request"]), str(b["operation"]), a.node, fallback(b["key_id"], "playground"))}
	}
	if out, ok := a.companyPublicAPI(r, b); ok {
		return out
	}
	if path == "/api/auth/signup" && method == "POST" {
		if singleCompany() && a.companyScope() != "" {
			fail(403, "This company is already configured. Ask an administrator for an invitation.")
		}
		email := strings.ToLower(required(b["email"], "Email", 254))
		if !emailRE.MatchString(email) || strings.ContainsAny(email, " \n") {
			fail(400, "Enter a valid email")
		}
		password := str(b["password"])
		if len([]rune(password)) < 12 || len(password) > 72 {
			fail(400, "Use at least 12 characters and at most 72 UTF-8 bytes")
		}
		name := required(b["name"], "Your name", 200)
		wsname := "Company"
		if !singleCompany() {
			wsname = required(b["workspace"], "Workspace name", 200)
		}
		if a.first("SELECT id FROM users WHERE email=$1", email)["id"] != nil {
			fail(409, "An account already exists for this email")
		}
		pw, e := bcrypt.GenerateFromPassword([]byte(password), 12)
		if e != nil {
			panic(e)
		}
		user := uid("usr_")
		ws := uid("ws_")
		a.createCompanyAccount(user, email, string(pw), name, ws, wsname, fallback(b["company"], name+"’s company"))
		a.seed(ws)
		if singleCompany() {
			a.exec("INSERT INTO deployment_settings VALUES('company_scope',$1) ON CONFLICT DO NOTHING", ws)
		}
		a.audit(ws, "workspace.created", ws)
		return Obj{"status": 201, "data": Obj{"token": a.token(user, ws, "session", "Portal session"), "user": Obj{"id": user, "email": email, "name": name}, "workspace": Obj{"id": ws, "name": wsname}}}
	}
	if path == "/api/auth/login" && method == "POST" {
		u := a.first("SELECT * FROM users WHERE email=$1", strings.ToLower(str(b["email"])))
		if u["id"] == nil || bcrypt.CompareHashAndPassword([]byte(str(u["password"])), []byte(str(b["password"]))) != nil {
			fail(401, "Incorrect email or password")
		}
		a.principal = Obj{"user_id": u["id"], "kind": "authentication"}
		if a.loginMFA(str(u["id"]), b) {
			return Obj{"data": Obj{"mfa_required": true}}
		}
		ws := a.first("SELECT w.* FROM workspaces w JOIN company_members cm ON cm.company_id=w.company_id WHERE cm.user_id=$1 AND (cm.role IN ('owner','admin') OR EXISTS(SELECT 1 FROM workspace_members wm WHERE wm.workspace_id=w.id AND wm.user_id=cm.user_id)) ORDER BY w.id LIMIT 1", u["id"])
		if singleCompany() {
			scope := a.companyScope()
			if a.membership(str(u["id"]), scope)["company_id"] == nil {
				fail(403, "This account is not a member of this company")
			}
			ws = a.first("SELECT * FROM workspaces WHERE id=$1", scope)
		}
		a.principal = Obj{"user_id": u["id"], "kind": "session", "role": a.membership(str(u["id"]), str(ws["id"]))["role"]}
		a.audit(str(ws["id"]), "auth.login", str(u["id"]))
		if str(b["recovery_code"]) != "" {
			a.audit(str(ws["id"]), "mfa.recovery_code_used", str(u["id"]))
		}
		return Obj{"data": Obj{"token": a.token(str(u["id"]), str(ws["id"]), "session", "Portal session"), "user": Obj{"id": u["id"], "name": u["name"], "email": u["email"]}, "workspace": Obj{"id": ws["id"], "name": ws["name"]}}}
	}
	if strings.HasPrefix(path, "/v1/") {
		if a.worker != nil && a.worker.domain == "api" {
			fail(403, "Use the AI gateway endpoint for inference")
		}
		who := a.auth(r, false)
		a.requireDomain(who, "ai")
		delete(b, "_froth_portkey_client_prompt")
		if prompt, render := portkeyRenderPath(path); render && method == "POST" {
			return a.portkeyRender(who, prompt, b)
		}
		b = a.portkeyConfig(who, r, b)
		if path == "/v1/models" && method == "GET" {
			items := []Obj{}
			for _, p := range a.records(str(who["workspace"]), "pipelines") {
				if flag(p["enabled"]) && (str(who["service_id"]) == "" || who["service_id"] == p["provider_id"]) {
					items = append(items, Obj{"id": p["alias"], "object": "model", "owned_by": "FrothAI Gateway"})
				}
			}
			return Obj{"data": Obj{"object": "list", "data": items}}
		}
		if method == "POST" && (path == "/v1/chat/completions" || path == "/v1/embeddings") {
			operation := "chat"
			if strings.HasSuffix(path, "embeddings") {
				operation = "embeddings"
			}
			return a.runInference(r.Context(), who, b, operation, r.Header.Get("X-Plac-Node"))
		}
		fail(404, "Endpoint not implemented in POC")
	}
	who := a.auth(r, true)
	if path == "/api/license" && method == "GET" {
		claims, err := deploymentLicense()
		status := "valid"
		if os.Getenv("LICENSE_REQUIRED") != "true" {
			status = "development"
		}
		if err != nil {
			return Obj{"data": Obj{"status": "invalid", "message": err.Error(), "enforced": os.Getenv("LICENSE_REQUIRED") == "true", "license": claims, "checked_at": time.Now().UTC()}}
		}
		return Obj{"data": Obj{"status": status, "enforced": os.Getenv("LICENSE_REQUIRED") == "true", "license": claims, "checked_at": time.Now().UTC()}}
	}
	if out, ok := a.mfaAPI(r, b, who); ok {
		return out
	}
	a.enforceServiceAccess(r, b, who)
	if out, ok := a.serviceAccessAPI(r, b, who); ok {
		return out
	}
	if out, ok := a.platformTokensAPI(r, b, who); ok {
		return out
	}
	ws := str(who["workspace"])
	if out, ok := a.tenancyAPI(r, b, who); ok {
		return out
	}
	if out, ok := a.apiPlaygroundAPI(r, b, who); ok {
		return out
	}
	if out, ok := a.workersAPI(r, b, who); ok {
		return out
	}
	if out, ok := a.brandingAPI(r, b, who); ok {
		return out
	}
	if out, ok := a.extensionAPI(r, b, who); ok {
		return out
	}
	if out, ok := a.flowAPI(r, b, who); ok {
		return out
	}
	if out, ok := a.upstreamsAPI(r, b, who); ok {
		return out
	}
	if out, ok := a.serviceAPI(r, b, who); ok {
		return out
	}
	if path == "/api/keys/import" {
		if method != "POST" {
			fail(405, "Use POST")
		}
		return a.importLegacyKey(who, b)
	}
	switch path {
	case "/api/openapi.json":
		if method != "GET" {
			fail(405, "Use GET")
		}
		return Obj{"data": openAPIDocument()}
	case "/api/auth/logout":
		if method != "POST" {
			fail(405, "Use POST")
		}
		a.exec("DELETE FROM tokens WHERE digest=$1", who["digest"])
		return Obj{"data": Obj{"ok": true}}
	case "/api/me":
		return Obj{"data": Obj{"user": a.first("SELECT id,name,email FROM users WHERE id=$1", who["user_id"]), "workspace": a.first("SELECT id,name,company_id FROM workspaces WHERE id=$1", ws), "company": a.first("SELECT id,name FROM companies WHERE id=$1", who["company_id"]), "role": who["role"], "service_grants": a.grants(who)}}
	case "/api/workspaces":
		if singleCompany() && method != "GET" {
			fail(403, "This deployment has one company and no workspace creation")
		}
		if method == "POST" {
			id := uid("ws_")
			name := required(b["name"], "Workspace name", 200)
			requireCompanyAdmin(who)
			a.exec("INSERT INTO workspaces(id,owner,name,company_id) VALUES($1,$2,$3,$4)", id, who["user_id"], name, who["company_id"])
			a.seed(id)
			return Obj{"status": 201, "data": Obj{"id": id, "name": name}}
		}
		if singleCompany() {
			return Obj{"data": Obj{"items": a.rows("SELECT w.id,w.name,w.company_id,c.name AS company_name FROM workspaces w JOIN companies c ON c.id=w.company_id WHERE w.id=$1", ws)}}
		}
		return Obj{"data": Obj{"items": a.rows("SELECT w.id,w.name,w.company_id,c.name AS company_name,cm.role FROM workspaces w JOIN companies c ON c.id=w.company_id JOIN company_members cm ON cm.company_id=c.id WHERE cm.user_id=$1 AND (cm.role IN ('owner','admin') OR EXISTS(SELECT 1 FROM workspace_members wm WHERE wm.workspace_id=w.id AND wm.user_id=cm.user_id)) ORDER BY c.name,w.name", who["user_id"])}}
	case "/api/plugins":
		return Obj{"data": Obj{"items": []Obj{{"id": "injection", "name": "Injection phrase filter", "description": "Go pattern matching; baseline detection, not a semantic safety guarantee."}, {"id": "email", "name": "Email privacy", "description": "Email matching and optional redaction."}, {"id": "secret", "name": "Output secret marker", "description": "Blocks output containing SECRET_."}, {"id": "contains", "name": "Custom phrase", "description": "Literal phrase matching; no arbitrary code execution."}, {"id": "length", "name": "Content length", "description": "Maximum character count."}}}}
	case "/api/playground":
		if method != "POST" {
			fail(405, "Use POST")
		}
		target := str(b["node"])
		delete(b, "node")
		return a.runInference(r.Context(), who, b, "chat", target)
	case "/api/nodes":
		items := []Obj{}
		for _, n := range a.visibleNodes() {
			items = append(items, Obj{"id": n["id"], "region": n["region"], "heartbeat": n["heartbeat"], "enabled": n["enabled"], "healthy": flag(n["enabled"]) && int64(num(n["heartbeat"])) > seconds()-workerHeartbeatWindowSeconds, "runtime": "Go", "version": "0.3.0", "role": "data-plane", "service_domain": a.workerDomain(str(n["id"])), "revision": n["revision"], "telemetry_pending": n["telemetry_pending"]})
		}
		return Obj{"data": Obj{"items": items, "enrollment": "Workers use a unique operator-provisioned node identity and persist encrypted snapshots locally. They do not connect to PostgreSQL."}}
	case "/api/keys":
		if method == "POST" {
			name := required(b["name"], "Key name", 200)
			if sid := str(b["service_id"]); sid != "" && a.record(ws, "providers", sid)["id"] == nil {
				fail(400, "Choose a configured AI connection")
			}
			domain := fallback(b["service_domain"], "ai")
			if aiOnly() && domain != "ai" {
				fail(400, "FrothAI keys are for AI services only")
			}
			if domain != "ai" && domain != "api" {
				fail(400, "Choose AI or API credentials")
			}
			raw := a.token(str(who["user_id"]), ws, "api", name)
			a.exec("UPDATE tokens SET service_domain=$1,service_id=$2 WHERE digest=$3", domain, str(b["service_id"]), hash(raw))
			if b["expires_days"] != nil {
				days := num(b["expires_days"])
				if days < 1 || days > 365 {
					fail(400, "Key expiry must be 1–365 days")
				}
				a.exec("UPDATE tokens SET expires=$1 WHERE digest=$2", seconds()+int64(days)*86400, hash(raw))
			}
			a.audit(ws, "key.created", name)
			return Obj{"status": 201, "data": Obj{"key": raw, "name": name}}
		}
		items := []Obj{}
		keyUsage := map[string]Obj{}
		for _, entry := range a.rows("SELECT data::jsonb->>'key_label' AS label,count(*) AS requests,COALESCE(sum((data::jsonb->>'tokens')::bigint),0) AS tokens FROM events WHERE workspace=$1 AND created>=$2 AND data::jsonb->>'type'='request' GROUP BY label", ws, seconds()-86400) {
			keyUsage[str(entry["label"])] = entry
		}
		for _, v := range a.rows("SELECT digest,name,created,expires,service_domain,service_id,revoked_at FROM tokens WHERE workspace=$1 AND kind='api' ORDER BY created DESC", ws) {
			if !platformAdmin(who) && !a.servicePermission(str(v["service_id"]), false) {
				continue
			}
			items = append(items, Obj{"revoked_at": v["revoked_at"], "usage_24h": keyUsage["key_"+hash(str(v["digest"]))[:10]], "key_label": "key_" + hash(str(v["digest"]))[:10], "service_id": v["service_id"], "id": v["digest"], "name": v["name"], "created": v["created"], "expires": v["expires"], "prefix": "froth_ai_…", "service_domain": v["service_domain"]})
		}
		return Obj{"data": Obj{"items": items}}
	case "/api/events", "/api/analytics":
		return a.telemetryAPI(r, ws, who)
	}
	if strings.HasPrefix(path, "/api/keys/") && method == "DELETE" {
		id := strings.TrimPrefix(path, "/api/keys/")
		a.exec("UPDATE tokens SET expires=LEAST(expires,$1),revoked_at=COALESCE(revoked_at,$1) WHERE digest=$2 AND workspace=$3 AND kind='api'", seconds(), id, ws)
		a.audit(ws, "key.revoked", id)
		return Obj{"data": Obj{"ok": true}}
	}
	if out, handled := a.migrationAPI(r, who); handled {
		return out
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) >= 2 && parts[0] == "api" && (parts[1] == "providers" || parts[1] == "prompts" || parts[1] == "guardrails" || parts[1] == "pipelines") {
		if len(parts) > 3 {
			fail(404, "Unknown resource")
		}
		kind := parts[1]
		id := ""
		if len(parts) > 2 {
			id = parts[2]
		}
		if method == "GET" {
			items := []Obj{}
			for _, m := range a.records(ws, kind) {
				items = append(items, public(m))
			}
			return Obj{"data": Obj{"items": items}}
		}
		old := Obj{}
		if id != "" {
			old = a.record(ws, kind, id)
			if old["id"] == nil {
				fail(404, "Resource not found")
			}
		}
		if method == "DELETE" {
			if id == "" {
				fail(400, "Resource id required")
			}
			for _, rt := range a.records(ws, "routes") {
				if str(rt["pipeline_id"]) == id {
					fail(409, "Detach this config from its route before deleting it")
				}
			}
			if kind != "pipelines" {
				for _, p := range a.records(ws, "pipelines") {
					used := str(p["provider_id"]) == id || str(p["fallback_id"]) == id || str(p["prompt_id"]) == id
					for _, v := range arr(p["targets"]) {
						used = used || str(obj(v)["provider_id"]) == id
					}
					for _, g := range stringArray(p["guardrail_ids"]) {
						used = used || g == id
					}
					if used {
						fail(409, "Detach this resource from its pipeline before deleting it")
					}
				}
			}
			a.exec("DELETE FROM resources WHERE id=$1 AND workspace=$2", id, ws)
			a.exec("DELETE FROM secrets WHERE id=$1 AND workspace=$2", id, ws)
			a.audit(ws, kind+".deleted", id)
			return Obj{"data": Obj{"ok": true}}
		}
		if method != "POST" && method != "PUT" {
			fail(405, "Method not supported")
		}
		if method == "PUT" && id == "" {
			fail(400, "Resource id required")
		}
		d := mergeResource(old, b)
		if id == "" {
			id = uid(kind[:3] + "_")
		}
		d["id"] = id
		d["name"] = required(d["name"], "Name", 200)
		if (kind == "prompts" || kind == "guardrails") && str(d["owner_service_id"]) != "" {
			if a.record(ws, "providers", str(d["owner_service_id"]))["id"] == nil {
				fail(400, "Choose an existing AI connection for this resource")
			}
		}
		a.checkMigrationActivation(ws, d, old, b, kind)
		switch kind {
		case "providers":
			if flag(d["pricing_enabled"]) {
				for _, field := range []string{"input_usd_per_million", "output_usd_per_million"} {
					rate, err := strconv.ParseFloat(str(d[field]), 64)
					if err != nil || rate < 0 || rate > 1000000 || math.IsNaN(rate) || math.IsInf(rate, 0) {
						fail(400, "Pricing requires non-negative USD rates per million tokens")
					}
					d[field] = rate
				}
			}
			a.safeProvider(d)
			d["model"] = required(d["model"], "Model", 200)
			if _, ok := d["enabled"]; !ok {
				d["enabled"] = true
			}
			u, _ := url.Parse(str(d["base_url"]))
			d["synthetic"] = u.Hostname() == "fixture"
			if key := str(b["api_key"]); key != "" {
				cipher := a.first("SELECT encode(pgp_sym_encrypt($1,$2),'base64') AS value", key, a.master)["value"]
				a.exec("INSERT INTO secrets VALUES($1,$2,$3) ON CONFLICT(id) DO UPDATE SET ciphertext=EXCLUDED.ciphertext WHERE secrets.workspace=EXCLUDED.workspace", id, ws, cipher)
				d["secret_ref"] = id
				d["has_secret"] = true
				d["credential_version"] = num(old["credential_version"]) + 1
			}
			delete(d, "api_key")
		case "prompts":
			if d["messages"] != nil {
				ms := validatePromptMessages(d["messages"])
				texts := []string{}
				for _, v := range ms {
					m := obj(v)
					if str(m["role"]) == "system" {
						texts = append(texts, str(m["content"]))
					}
				}
				d["template"] = strings.Join(texts, "\n")
				if d["template"] == "" {
					d["template"] = "[Message template]"
				}
			}
			d["template"] = required(d["template"], "Template", 20000)
			if d["variables"] == nil {
				d["variables"] = Obj{}
			}
			if _, ok := d["variables"].(map[string]any); !ok {
				fail(400, "variables must be a JSON object")
			}
			versions := arr(old["versions"])
			if old["id"] != nil {
				versions = append(versions, Obj{"version": old["version"], "template": old["template"], "variables": old["variables"], "messages": old["messages"]})
			}
			d["versions"] = versions
			d["version"] = num(old["version"]) + 1
		case "guardrails":
			validateExtendedGuard(d)
			if str(d["plugin"]) == "integration_required" && flag(d["enabled"]) {
				fail(400, "This source guardrail requires an integration before it can run")
			}
			plugin := str(d["plugin"])
			if plugin != "injection" && plugin != "email" && plugin != "secret" && plugin != "contains" && plugin != "length" && plugin != "regex" && plugin != "json" && plugin != "integration_required" {
				fail(400, "Unknown plugin")
			}
			if str(d["stage"]) != "input" && str(d["stage"]) != "output" {
				fail(400, "Invalid guardrail stage")
			}
			if s := str(d["action"]); s != "block" && s != "redact" && s != "observe" {
				fail(400, "Invalid guardrail action")
			}
			if plugin == "contains" {
				d["pattern"] = required(d["pattern"], "Phrase", 500)
			}
			if plugin == "length" && (num(d["max_chars"]) < 1 || num(d["max_chars"]) > 200000) {
				fail(400, "Maximum characters must be 1–200000")
			}
			if _, ok := d["enabled"]; !ok {
				d["enabled"] = true
			}
		case "pipelines":
			validateAIConfig(d)
			for _, v := range arr(d["targets"]) {
				if a.record(ws, "providers", str(obj(v)["provider_id"]))["id"] == nil {
					fail(400, "Routing target does not exist")
				}
			}
			d["alias"] = required(d["alias"], "Model alias", 200)
			if !regexp.MustCompile(`^[A-Za-z0-9_-]+$`).MatchString(str(d["alias"])) {
				fail(400, "Alias must contain letters, numbers, underscores or hyphens")
			}
			for _, p := range a.records(ws, kind) {
				if str(p["alias"]) == str(d["alias"]) && str(p["id"]) != id {
					fail(409, "Model alias already exists")
				}
			}
			if a.record(ws, "providers", str(d["provider_id"]))["id"] == nil {
				fail(400, "Choose an existing provider")
			}
			if fid := str(d["fallback_id"]); fid != "" && a.record(ws, "providers", fid)["id"] == nil {
				fail(400, "Fallback provider does not exist")
			}
			if pid := str(d["prompt_id"]); pid != "" {
				p := a.record(ws, "prompts", pid)
				if p["id"] == nil {
					fail(400, "Prompt does not exist")
				}
				pin := num(b["prompt_version"])
				if pin == 0 {
					pin = num(p["version"])
				}
				found := pin == num(p["version"])
				for _, v := range arr(p["versions"]) {
					if num(obj(v)["version"]) == pin {
						found = true
					}
				}
				if !found {
					fail(400, "Prompt version does not exist")
				}
				d["prompt_version"] = pin
			} else {
				d["prompt_version"] = 0
			}
			if d["guardrail_ids"] == nil {
				d["guardrail_ids"] = []any{}
			}
			if _, ok := d["guardrail_ids"].([]any); !ok {
				fail(400, "guardrail_ids must be an array")
			}
			for _, g := range stringArray(d["guardrail_ids"]) {
				if a.record(ws, "guardrails", g)["id"] == nil {
					fail(400, "Guardrail does not exist")
				}
			}
			if d["rpm"] == nil {
				d["rpm"] = 60
			}
			if n := num(d["rpm"]); n < 0 || n > 10000 {
				fail(400, "RPM must be 0–10000 (zero is unlimited)")
			}
			if d["cache_ttl"] == nil {
				d["cache_ttl"] = 300
			}
			if n := num(d["cache_ttl"]); n < 1 || n > 86400 {
				fail(400, "Cache TTL must be 1–86400 seconds")
			}
			if _, ok := d["enabled"]; !ok {
				d["enabled"] = true
			}
			if _, ok := d["cache_enabled"]; !ok {
				d["cache_enabled"] = false
			}
			d["revision"] = num(old["revision"]) + 1
		}
		a.save(ws, kind, d)
		a.audit(ws, kind+".saved", id)
		status := 201
		if method == "PUT" {
			status = 200
		}
		return Obj{"status": status, "data": public(d)}
	}
	fail(404, "Route not found")
	return nil
}
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	local := *a
	a = &local
	if a.role == "control-plane" && strings.HasPrefix(r.URL.Path, "/api/") {
		r.URL.Path = strings.TrimRight(r.URL.Path, "/")
	}
	defer func() {
		if v := recover(); v != nil {
			code := 500
			message := "Runtime error; inspect local logs"
			if f, ok := v.(fault); ok {
				code = f.code
				message = f.message
				if f.traceID != "" {
					w.Header().Set("X-Plac-Trace-ID", f.traceID)
					w.Header().Set("X-Plac-Request-ID", f.requestID)
				}
			} else if e, ok := v.(*pgconn.PgError); ok && e.Code == "23505" {
				code = 409
				message = "This resource already exists"
			} else if e, ok := v.(*pgconn.PgError); ok && (e.Code == "55P03" || e.Code == "57014") {
				code = 503
				message = "Configuration is busy; retry shortly"
			} else {
				log.Printf("request failed: %T", v)
			}
			a.recordAuthFailure(r, code)
			a.earlyAIFailure(w, r, code, message)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(Obj{"error": Obj{"message": message, "type": "request_error"}})
		}
	}()
	ctx, cancel := context.WithTimeout(r.Context(), 65*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	a.requestCtx = ctx
	prepareNativeRequest(w, r)
	if a.role == "control-plane" {
		a.managementRequestID = uid("mgmt_")
		a.managementMethod = r.Method
		a.managementPath = r.URL.Path
		a.sourceIP = r.Header.Get("X-Real-IP")
		w.Header().Set("X-Froth-Management-ID", a.managementRequestID)
	}
	if a.role == "control-plane" {
		authRateLimit(w, r)
	}
	if r.URL.Path == "/_froth/health" {
		r.URL.Path = "/health"
	} else if r.URL.Path == "/_froth/ready" {
		r.URL.Path = "/ready"
	} else if a.worker != nil && !strings.HasPrefix(r.URL.Path, "/internal/") && r.URL.Path != "/ready" {
		r.Header.Set("X-Froth-Ingress", "direct")
	}
	if aiOnly() && !aiEndpointAllowed(r.URL.Path) {
		fail(404, "FrothAI Gateway exposes AI functionality only")
	}
	// License checks apply on both ingress paths; management and renewal stay available.
	if strings.HasPrefix(r.URL.Path, "/v1/") || strings.HasPrefix(r.URL.Path, "/proxy/") || r.URL.Path == "/api/playground" || r.URL.Path == "/internal/infer" {
		if _, err := deploymentLicense(); err != nil {
			fail(402, err.Error())
		}
	}
	if a.servePortal(w, r) {
		return
	}
	if a.worker != nil && r.Header.Get("X-Froth-Ingress") == "direct" {
		a = a.pinWorker()
		if _, found := a.directRoute(r); found {
			a.proxyHTTP(w, r)
			return
		}
		if !workerAIPath(r.URL.Path) {
			a.routeMiss(w, r)
		}
	}
	if a.worker != nil {
		if r.URL.Path != "/health" && r.URL.Path != "/ready" {
			a = a.pinWorker()
		}
	}

	if a.role == "control-plane" && r.Method != "GET" && !strings.HasPrefix(r.URL.Path, "/internal/") {
		if origin := r.Header.Get("Origin"); origin != "" {
			u, e := url.Parse(origin)
			if e != nil || u.Host != r.Host || (u.Scheme != "http" && u.Scheme != "https") {
				fail(403, "Cross-origin management request rejected")
			}
		}
		if r.Header.Get("Authorization") == "" {
			if _, e := r.Cookie("frothai_ai_session"); e == nil && r.Header.Get("Origin") == "" {
				fail(403, "Origin is required for cookie-authenticated changes")
			}
		}
	}
	if strings.HasPrefix(r.URL.Path, "/proxy/") {
		a.proxyHTTP(w, r)
		return
	}
	if a.role == "control-plane" && r.URL.Path == "/api/branding/logo" {
		a.uploadLogo(w, r)
		return
	}
	body := Obj{}
	if r.Method == "POST" || r.Method == "PUT" {
		body = decodeObject(w, r, 256*1024)
	}
	var mutation pgx.Tx
	if a.db != nil && transactionalMutation(r) {
		workspace := ""
		if r.URL.Path != "/api/auth/signup" && r.URL.Path != "/api/auth/join" && r.URL.Path != "/api/auth/login" {
			workspace = str(a.auth(r, true)["workspace"])
		}
		var e error
		mutation, e = a.db.Begin(ctx)
		if e != nil {
			panic(e)
		}
		defer mutation.Rollback(ctx)
		if singleCompany() && (r.URL.Path == "/api/auth/signup" || r.URL.Path == "/api/auth/join") {
			if _, e = mutation.Exec(ctx, "SELECT pg_advisory_xact_lock(81118224)"); e != nil {
				panic(e)
			}
		}
		if _, e = mutation.Exec(ctx, "SET LOCAL lock_timeout = '5s'; SET LOCAL statement_timeout = '10s'"); e != nil {
			panic(e)
		}
		if workspace != "" {
			if _, e = mutation.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "workspace:"+workspace); e != nil {
				panic(e)
			}
		}
		a.tx = mutation
	}

	out := a.dispatch(r, body)
	if mutation != nil {
		if e := mutation.Commit(ctx); e != nil {
			panic(e)
		}
	}
	if (r.URL.Path == "/api/auth/login" || r.URL.Path == "/api/auth/signup" || r.URL.Path == "/api/auth/join") && str(obj(out["data"])["token"]) != "" {
		http.SetCookie(w, &http.Cookie{Name: "frothai_ai_session", Value: str(obj(out["data"])["token"]), Path: "/api", HttpOnly: true, Secure: externalHTTPS(r), SameSite: http.SameSiteStrictMode, MaxAge: 43200})
	}
	if r.URL.Path == "/api/auth/logout" {
		http.SetCookie(w, &http.Cookie{Name: "frothai_ai_session", Path: "/api", HttpOnly: true, Secure: externalHTTPS(r), SameSite: http.SameSiteStrictMode, MaxAge: -1})
	}
	status := num(out["status"])
	if status == 0 {
		status = 200
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Plac-Runtime", a.node)
	setTimingHeaders(w, out, started)
	payloadMeta := obj(out["data"])
	meta := obj(payloadMeta["frothai"])
	if id := fallback(meta["trace_id"], str(payloadMeta["trace_id"])); id != "" {
		w.Header().Set("X-Plac-Trace-ID", id)
		w.Header().Set("X-Froth-Trace-ID", id)
	}
	if flag(out["stream"]) && status == 200 {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-Accel-Buffering", "no")
		w.Header().Set("X-Plac-Stream-Mode", "validated-buffered")
		w.WriteHeader(200)
		payload := obj(out["data"])
		choices := arr(payload["choices"])
		text := []rune(str(obj(obj(choices[0])["message"])["content"]))
		flush, _ := w.(http.Flusher)
		for i := 0; i < len(text); i += 32 {
			end := i + 32
			if end > len(text) {
				end = len(text)
			}
			chunk := Obj{"id": payload["id"], "object": "chat.completion.chunk", "model": payload["model"], "choices": []any{Obj{"index": 0, "delta": Obj{"content": string(text[i:end])}, "finish_reason": nil}}}
			if _, e := fmt.Fprintf(w, "data: %s\n\n", jsonstr(chunk)); e != nil {
				return
			}
			if flush != nil {
				flush.Flush()
			}
			if ctx.Err() != nil {
				return
			}
		}
		last := Obj{"id": payload["id"], "object": "chat.completion.chunk", "choices": []any{Obj{"index": 0, "delta": Obj{}, "finish_reason": fallback(obj(choices[0])["finish_reason"], "stop")}}, "usage": payload["usage"], "frothai": payload["frothai"]}
		_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", jsonstr(last))
		if flush != nil {
			flush.Flush()
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(out["data"])
}
func (a *App) beat() {
	a.exec("INSERT INTO nodes(id,url,region,heartbeat) VALUES($1,$2,$3,$4) ON CONFLICT(id) DO UPDATE SET url=EXCLUDED.url,heartbeat=EXCLUDED.heartbeat", a.node, a.base, fallback(os.Getenv("NODE_REGION"), "local"), seconds())
}
func main() {
	secret := os.Getenv("NODE_SECRET")
	if len(secret) < 32 {
		log.Fatal("NODE_SECRET of at least 32 characters required")
	}
	if os.Getenv("APP_ROLE") == "data-plane" {
		runWorker(secret)
		return
	}
	dburl := url.URL{Scheme: "postgres", Host: fallback(os.Getenv("DB_HOST"), "database") + ":5432", Path: "placpassport", User: url.UserPassword("placpassport", os.Getenv("DB_PASSWORD")), RawQuery: "sslmode=disable"}
	pool, e := pgxpool.New(context.Background(), dburl.String())
	if e != nil {
		log.Fatal(e)
	}
	defer pool.Close()
	a := &App{db: pool, node: fallback(os.Getenv("NODE_ID"), "runtime-local"), base: fallback(os.Getenv("NODE_URL"), "http://runtime-local:8080"), secret: secret, master: fallback(os.Getenv("ENCRYPTION_KEY"), secret), client: gatewayHTTPClient(60 * time.Second)}
	a.role = fallback(os.Getenv("APP_ROLE"), "combined")
	a.nodeTokens = map[string]string{}
	for _, item := range strings.Split(os.Getenv("NODE_TOKENS"), ",") {
		pair := strings.SplitN(item, ":", 2)
		if len(pair) == 2 && len(pair[1]) >= 32 {
			a.nodeTokens[pair[0]] = pair[1]
		}
	}
	conn, e := pool.Acquire(context.Background())
	if e != nil {
		log.Fatal(e)
	}
	_, e = conn.Exec(context.Background(), "SELECT pg_advisory_lock(81118222)")
	if e != nil {
		log.Fatal(e)
	}
	schema := `CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE TABLE IF NOT EXISTS users(id TEXT PRIMARY KEY,email TEXT UNIQUE NOT NULL,password TEXT NOT NULL,name TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS workspaces(id TEXT PRIMARY KEY,owner TEXT NOT NULL,name TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS tokens(digest TEXT PRIMARY KEY,user_id TEXT NOT NULL,workspace TEXT NOT NULL,kind TEXT NOT NULL,name TEXT NOT NULL,expires BIGINT NOT NULL,created BIGINT NOT NULL);
CREATE TABLE IF NOT EXISTS resources(id TEXT PRIMARY KEY,workspace TEXT NOT NULL,kind TEXT NOT NULL,data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS secrets(id TEXT PRIMARY KEY,workspace TEXT NOT NULL,ciphertext TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS events(id TEXT PRIMARY KEY,workspace TEXT NOT NULL,created BIGINT NOT NULL,data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS nodes(id TEXT PRIMARY KEY,url TEXT NOT NULL,region TEXT NOT NULL,heartbeat BIGINT NOT NULL,enabled BOOLEAN NOT NULL DEFAULT TRUE);
CREATE TABLE IF NOT EXISTS cache(id TEXT PRIMARY KEY,workspace TEXT NOT NULL,expires BIGINT NOT NULL,data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS quotas(id TEXT PRIMARY KEY,used INT NOT NULL);
CREATE INDEX IF NOT EXISTS events_workspace_created ON events(workspace,created);
CREATE INDEX IF NOT EXISTS resources_workspace_kind ON resources(workspace,kind);`
	if _, e = conn.Exec(context.Background(), schema+tenantSchema+flowSchema+companyModeSchema+serviceAccessSchema+telemetrySchema+mfaSchema); e != nil {
		log.Fatal(e)
	}
	_, _ = conn.Exec(context.Background(), "SELECT pg_advisory_unlock(81118222)")
	conn.Release()
	// Bootstrap retains the legacy database owner solely for additive migrations.
	// All request handling uses a non-owner role without superuser/BYPASSRLS.
	if password := os.Getenv("DB_APP_PASSWORD"); len(password) >= 32 {
		if _, e = pool.Exec(context.Background(), `DO $$ BEGIN IF NOT EXISTS(SELECT 1 FROM pg_roles WHERE rolname='frothai_app') THEN CREATE ROLE frothai_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOBYPASSRLS; END IF; END $$; GRANT CONNECT ON DATABASE placpassport TO frothai_app; GRANT USAGE ON SCHEMA public TO frothai_app; GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA public TO frothai_app;`); e != nil {
			log.Fatal(e)
		}
		var statement string
		if e = pool.QueryRow(context.Background(), "SELECT format('ALTER ROLE frothai_app PASSWORD %L',$1::text)", password).Scan(&statement); e != nil {
			log.Fatal(e)
		}
		if _, e = pool.Exec(context.Background(), statement); e != nil {
			log.Fatal(e)
		}
		dburl.User = url.UserPassword("frothai_app", password)
		appPool, err := pgxpool.New(context.Background(), dburl.String())
		if err != nil {
			log.Fatal(err)
		}
		defer appPool.Close()
		a.db = appPool
	}
	if a.role != "control-plane" {
		a.beat()
	}
	go func() {
		for range time.Tick(10 * time.Second) {
			func() {
				defer func() {
					if recover() != nil {
						log.Print("node heartbeat failed")
					}
				}()
				if a.role != "control-plane" {
					a.beat()
				}
			}()
		}
	}()
	serve(a)
}
func serve(a *App) {
	if a.draining == nil {
		a.draining = &atomic.Bool{}
	}
	certFile, keyFile := os.Getenv("TLS_CERT_FILE"), os.Getenv("TLS_KEY_FILE")
	if (certFile == "") != (keyFile == "") {
		log.Fatal("TLS_CERT_FILE and TLS_KEY_FILE must be supplied together")
	}
	server := &http.Server{TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12}, Addr: ":8080", Handler: a, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 90 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 32 * 1024}
	go func() {
		log.Printf("FrothAI Gateway Go runtime %s listening on 8080", a.node)
		var e error
		if certFile != "" {
			e = server.ListenAndServeTLS(certFile, keyFile)
		} else {
			e = server.ListenAndServe()
		}
		if e != nil && !errors.Is(e, http.ErrServerClosed) {
			log.Fatal(e)
		}
	}()
	var plain *http.Server
	if os.Getenv("ALLOW_HTTP") == "true" && certFile != "" {
		plain = &http.Server{Addr: ":8081", Handler: a, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 90 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 32 * 1024}
		go func() {
			if e := plain.ListenAndServe(); e != nil && !errors.Is(e, http.ErrServerClosed) {
				log.Fatal(e)
			}
		}()
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	<-stop
	a.draining.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	_ = server.Shutdown(ctx)
	if plain != nil {
		_ = plain.Shutdown(ctx)
	}
}
