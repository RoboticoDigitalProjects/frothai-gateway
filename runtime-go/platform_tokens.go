package main

import (
	"net/http"
	"strings"
)

func (a *App) platformTokensAPI(r *http.Request, b, who Obj) (Obj, bool) {
	if !strings.HasPrefix(r.URL.Path, "/api/platform-tokens") {
		return nil, false
	}
	user := str(who["user_id"])
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) > 3 || parts[1] != "platform-tokens" {
		fail(404, "Unknown token endpoint")
	}
	if r.Method == "GET" {
		return Obj{"data": Obj{"items": a.rows("SELECT digest AS id,name,created,expires FROM tokens WHERE user_id=$1 AND kind='platform' ORDER BY created DESC", user)}}, true
	}
	if r.Method == "DELETE" && len(parts) == 3 {
		a.exec("DELETE FROM tokens WHERE digest=$1 AND user_id=$2 AND kind='platform'", parts[2], user)
		return Obj{"data": Obj{"ok": true}}, true
	}
	if r.Method != "POST" || len(parts) != 2 {
		fail(405, "Use GET, POST or DELETE")
	}
	if who["kind"] != "session" {
		fail(403, "Sign in with a portal session to create automation tokens")
	}
	name := required(b["name"], "Token name", 100)
	days := num(b["expires_days"])
	if days < 1 || days > 365 {
		fail(400, "Expiry must be 1–365 days")
	}
	raw := uid("froth_platform_")
	expiry := seconds() + int64(days)*86400
	a.exec("INSERT INTO tokens(digest,user_id,workspace,kind,name,expires,created) VALUES($1,$2,$3,'platform',$4,$5,$6)", hash(raw), user, who["workspace"], name, expiry, seconds())
	a.audit(str(who["workspace"]), "platform_token.created", name)
	return Obj{"status": 201, "data": Obj{"token": raw, "expires": expiry, "note": "Shown once. Uses the issuing user's live role and service grants; never grants data-plane inference access."}}, true
}
