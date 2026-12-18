package main

import (
	"golang.org/x/crypto/bcrypt"
	"net/http"
	"os"
	"strings"
)

const companyModeSchema = `
CREATE TABLE IF NOT EXISTS deployment_settings(id text PRIMARY KEY,value text NOT NULL);
ALTER TABLE tokens ADD COLUMN IF NOT EXISTS service_domain text NOT NULL DEFAULT 'ai';
INSERT INTO deployment_settings(id,value)
SELECT 'company_scope',r.workspace FROM resources r JOIN workspaces w ON w.id=r.workspace JOIN users u ON u.id=w.owner
WHERE r.kind='services' AND r.data::jsonb->>'name'='health-gateway' AND u.email NOT LIKE '%@example.test' LIMIT 1 ON CONFLICT DO NOTHING;
INSERT INTO deployment_settings(id,value)
SELECT 'company_scope',w.id FROM workspaces w JOIN users u ON u.id=w.owner WHERE u.email NOT LIKE '%@example.test'
ORDER BY (SELECT count(*) FROM resources r WHERE r.workspace=w.id) DESC,w.id LIMIT 1 ON CONFLICT DO NOTHING;
UPDATE resources SET data=(data::jsonb||jsonb_build_object('domain','api'))::text WHERE kind='flowpolicies' AND NOT(data::jsonb?'domain');
INSERT INTO resources(id,workspace,kind,data)
SELECT p.id||'_ai',p.workspace,'flowpolicies',(p.data::jsonb||jsonb_build_object('id',p.id||'_ai','name',p.data::jsonb->>'name'||' · AI','domain','ai'))::text
FROM resources p WHERE p.kind='flowpolicies' AND EXISTS(SELECT 1 FROM resources r WHERE r.kind='routes' AND r.workspace=p.workspace AND r.data::jsonb->>'target_kind'='ai' AND r.data::jsonb->>'flow_policy_id'=p.id)
ON CONFLICT DO NOTHING;
UPDATE resources r SET data=(r.data::jsonb||jsonb_build_object('flow_policy_id',r.data::jsonb->>'flow_policy_id'||'_ai'))::text
WHERE r.kind='routes' AND r.data::jsonb->>'target_kind'='ai' AND EXISTS(SELECT 1 FROM resources p WHERE p.id=r.data::jsonb->>'flow_policy_id' AND p.kind='flowpolicies' AND p.data::jsonb->>'domain'='api');
`

func singleCompany() bool { return os.Getenv("SINGLE_COMPANY_MODE") == "true" }
func (a *App) companyScope() string {
	return str(a.first("SELECT value FROM deployment_settings WHERE id='company_scope'")["value"])
}
func nodeDomain(id string) string {
	for _, v := range strings.Split(os.Getenv("NODE_DOMAINS"), ",") {
		p := strings.SplitN(v, "=", 2)
		if len(p) == 2 && p[0] == id {
			return p[1]
		}
	}
	return ""
}
func (a *App) requireDomain(who Obj, domain string) {
	if d := str(who["service_domain"]); d != "" && d != domain {
		fail(403, "This credential is restricted to "+d+" services")
	}
}
func (a *App) companyPublicAPI(r *http.Request, b Obj) (Obj, bool) {
	if r.URL.Path == "/api/deployment" && r.Method == "GET" {
		return Obj{"data": Obj{"single_company": singleCompany(), "initialized": a.companyScope() != "", "grpc": false, "tool_calling": "openai-functions-v1", "temporary_mode": os.Getenv("TEMP_MODE") == "true"}}, true
	}
	if r.URL.Path != "/api/auth/join" || r.Method != "POST" {
		return nil, false
	}
	if !singleCompany() {
		fail(404, "Not available")
	}
	scope := a.companyScope()
	inv := a.first("SELECT * FROM invitations WHERE digest=$1 AND expires>$2", hash(str(b["token"])), seconds())
	email := strings.ToLower(required(b["email"], "Email", 254))
	if inv["digest"] == nil || str(inv["email"]) != email {
		fail(400, "Invitation is invalid, expired or belongs to another email")
	}
	if str(inv["company_id"]) != str(a.first("SELECT company_id FROM workspaces WHERE id=$1", scope)["company_id"]) {
		fail(403, "Invitation belongs to an archived company")
	}
	password := str(b["password"])
	u := a.first("SELECT * FROM users WHERE email=$1", email)
	if u["id"] == nil {
		if len([]rune(password)) < 12 || len(password) > 72 {
			fail(400, "Use 12–72 password characters")
		}
		pw, e := bcrypt.GenerateFromPassword([]byte(password), 12)
		if e != nil {
			panic(e)
		}
		u = Obj{"id": uid("usr_"), "name": required(b["name"], "Name", 200), "email": email}
		a.exec("INSERT INTO users VALUES($1,$2,$3,$4)", u["id"], email, string(pw), u["name"])
	} else if bcrypt.CompareHashAndPassword([]byte(str(u["password"])), []byte(password)) != nil {
		fail(401, "Incorrect existing-account password")
	}
	if a.loginMFA(str(u["id"]), b) {
		return Obj{"data": Obj{"mfa_required": true}}, true
	}
	consumed := a.first("DELETE FROM invitations WHERE digest=$1 AND expires>$2 RETURNING company_id,role", hash(str(b["token"])), seconds())
	if consumed["company_id"] == nil {
		fail(400, "Invitation was already used")
	}
	a.exec("INSERT INTO company_members VALUES($1,$2,$3) ON CONFLICT DO NOTHING", consumed["company_id"], u["id"], consumed["role"])
	a.exec("INSERT INTO workspace_members VALUES($1,$2) ON CONFLICT DO NOTHING", scope, u["id"])
	a.principal = Obj{"user_id": u["id"], "role": consumed["role"], "kind": "invitation"}
	a.audit(scope, "member.joined", str(u["id"]))
	w := a.first("SELECT id,name FROM workspaces WHERE id=$1", scope)
	return Obj{"data": Obj{"token": a.token(str(u["id"]), scope, "session", "Portal session"), "user": Obj{"id": u["id"], "name": u["name"], "email": email}, "workspace": w}}, true
}

func bundleChecksum(b *Bundle) string {
	m := Obj{"resources": b.Resources, "tokens": b.Tokens, "credentials": b.Credentials}
	if b.Domain != "" {
		m["domain"] = b.Domain
	}
	return hash(jsonstr(m))
}
func filterBundle(b *Bundle, domain, scope string) {
	b.Domain = domain
	resources := []Obj{}
	allowed := map[string]bool{}
	for _, r := range b.Resources {
		if scope != "" && str(r["workspace"]) != scope {
			continue
		}
		m := obj(r["data"])
		kind := str(r["kind"])
		keep := domain == "" || domain == "shared"
		if domain == "shared" && (kind == "worker_registry" || kind == "extensions") {
			keep = false
		}
		if domain == "ai" {
			keep = kind == "providers" || kind == "pipelines" || kind == "prompts" || kind == "guardrails" || kind == "routes" && str(m["target_kind"]) == "ai" || kind == "flowpolicies" && str(m["domain"]) == "ai"
		}
		if domain == "api" {
			keep = kind == "upstreams" || kind == "services" || kind == "routes" && str(m["target_kind"]) != "ai" || kind == "flowpolicies" && str(m["domain"]) != "ai" || kind == "extensions"
		}
		if keep {
			if kind == "flowpolicies" {
				for _, v := range arr(m["versions"]) {
					ref := str(obj(obj(obj(v)["config"])["auth"])["secret_ref"])
					if ref != "" {
						allowed[str(r["workspace"])+":"+ref] = true
					}
				}
			}
			resources = append(resources, r)
			if ref := str(m["secret_ref"]); ref != "" {
				allowed[str(r["workspace"])+":"+ref] = true
			}
		}
	}
	b.Resources = resources
	tokens := []Obj{}
	for _, t := range b.Tokens {
		if (scope == "" || str(t["workspace"]) == scope) && (domain == "" || domain == "shared" || str(t["service_domain"]) == domain) {
			tokens = append(tokens, t)
		}
	}
	b.Tokens = tokens
	credentials := map[string]string{}
	for k, v := range b.Credentials {
		if allowed[k] {
			credentials[k] = v
		}
	}
	b.Credentials = credentials
}
