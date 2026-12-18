package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Runs after the failed mutation has rolled back. Never persist request bodies,
// email/password guesses, seeds, OTPs, recovery codes or session tokens.
func (a *App) recordAuthFailure(r *http.Request, status int) {
	if a.db == nil || r.Method != "POST" || !strings.HasPrefix(r.URL.Path, "/api/auth/") || status < 400 || status >= 500 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ws := str(obj(a.principal)["workspace"])
	if ws == "" {
		_ = a.db.QueryRow(ctx, "SELECT value FROM deployment_settings WHERE id='company_scope'").Scan(&ws)
	}
	if ws == "" {
		return
	}
	event := Obj{"id": uid("evt_"), "type": "audit", "action": "auth.verification_failed", "actor_id": obj(a.principal)["user_id"], "actor_type": "authentication", "actor": "Sign-in / security verification", "entity": fallback(obj(a.principal)["user_id"], "unknown"), "created": seconds(), "source_ip": a.sourceIP, "request_id": a.managementRequestID, "path": r.URL.Path, "method": r.Method, "status": status, "node": a.node}
	if _, err := a.db.Exec(ctx, "INSERT INTO events VALUES($1,$2,$3,$4)", event["id"], ws, event["created"], jsonstr(event)); err != nil {
		log.Print("authentication audit write failed")
	}
}

// Deliberately separate from users: never select seeds with profile data or ship
// them in worker configuration snapshots. Seed ciphertext is bound to its user.
const mfaSchema = `CREATE TABLE IF NOT EXISTS user_mfa(
 user_id text PRIMARY KEY REFERENCES users(id),
 secret text NOT NULL DEFAULT '', pending text NOT NULL DEFAULT '',
 pending_expires bigint NOT NULL DEFAULT 0, enabled_at bigint NOT NULL DEFAULT 0,
 last_step bigint NOT NULL DEFAULT -1, recovery text NOT NULL DEFAULT '[]');`

var mfaGate = struct {
	sync.Mutex
	clients map[string]loginBucket
}{clients: map[string]loginBucket{}}

// Account-scoped in addition to the existing source-IP limiter. Failed requests
// roll their DB transaction back, so their attempt budget must live outside it.
func mfaRateLimit(user string) {
	now := time.Now()
	mfaGate.Lock()
	defer mfaGate.Unlock()
	b, ok := mfaGate.clients[user]
	if !ok {
		if len(mfaGate.clients) >= 10000 {
			for id, old := range mfaGate.clients {
				if now.Sub(old.last) > 15*time.Minute {
					delete(mfaGate.clients, id)
				}
			}
			if len(mfaGate.clients) >= 10000 {
				fail(429, "MFA verification is busy; try again later")
			}
		}
		b = loginBucket{tokens: 5, last: now}
	}
	b.tokens += now.Sub(b.last).Seconds() / 60
	if b.tokens > 5 {
		b.tokens = 5
	}
	b.last = now
	if b.tokens < 1 {
		mfaGate.clients[user] = b
		fail(429, "Too many MFA attempts; wait a minute and try again")
	}
	b.tokens--
	mfaGate.clients[user] = b
}

func totpCode(secret string, step int64, digits int) string {
	key, e := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if e != nil {
		panic(e)
	}
	counter := make([]byte, 8)
	binary.BigEndian.PutUint64(counter, uint64(step))
	mac := hmac.New(sha1.New, key)
	mac.Write(counter)
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 15
	n := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	mod := uint32(1000000)
	if digits == 8 {
		mod = 100000000
	}
	return fmt.Sprintf("%0*d", digits, n%mod)
}
func matchTOTP(secret, code string, now, last int64) (int64, bool) {
	if len(code) != 6 || strings.IndexFunc(code, func(c rune) bool { return c < '0' || c > '9' }) >= 0 {
		return 0, false
	}
	for _, delta := range []int64{0, -1, 1} {
		step := now/30 + delta
		if step > last && subtle.ConstantTimeCompare([]byte(totpCode(secret, step, 6)), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}
func recoveryHash(user, code string) string {
	return hash("froth-mfa-recovery:" + user + ":" + strings.ToLower(strings.TrimSpace(code)))
}
func recoveryCodes(user string) ([]string, []string) {
	codes, hashes := []string{}, []string{}
	for i := 0; i < 10; i++ {
		raw := make([]byte, 12)
		if _, e := rand.Read(raw); e != nil {
			panic(e)
		}
		s := hex.EncodeToString(raw)
		code := s[:8] + "-" + s[8:16] + "-" + s[16:]
		codes = append(codes, code)
		hashes = append(hashes, recoveryHash(user, code))
	}
	return codes, hashes
}
func (a *App) sealMFA(user, seed string) string {
	data, e := seal(a.master+":mfa:"+user, []byte(seed))
	if e != nil {
		panic(e)
	}
	return base64.StdEncoding.EncodeToString(data)
}
func (a *App) openMFA(user, cipher string) string {
	data, e := base64.StdEncoding.DecodeString(cipher)
	if e != nil {
		panic(e)
	}
	plain, e := unseal(a.master+":mfa:"+user, data)
	if e != nil {
		panic(e)
	}
	return string(plain)
}
func (a *App) mfaState(user string) Obj {
	if a.tx == nil {
		fail(500, "MFA changes require a transaction")
	}
	a.exec("SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "mfa:"+user)
	return a.first("SELECT * FROM user_mfa WHERE user_id=$1 FOR UPDATE", user)
}
func (a *App) requirePassword(user, password string) {
	u := a.first("SELECT password FROM users WHERE id=$1", user)
	if u["password"] == nil || bcrypt.CompareHashAndPassword([]byte(str(u["password"])), []byte(password)) != nil {
		fail(401, "Incorrect password")
	}
}

// Consumes the time step or recovery code under a per-user DB lock. The caller's
// session issuance/config change commits atomically with factor consumption.
func (a *App) verifyMFA(user string, state, b Obj) bool {
	if num(state["enabled_at"]) == 0 {
		return false
	}
	mfaRateLimit(user)
	if code := str(b["recovery_code"]); code != "" {
		hashes := []string{}
		decodeJSON(str(state["recovery"]), &hashes)
		digest := recoveryHash(user, code)
		for i, h := range hashes {
			if subtle.ConstantTimeCompare([]byte(h), []byte(digest)) == 1 {
				hashes = append(hashes[:i], hashes[i+1:]...)
				a.exec("UPDATE user_mfa SET recovery=$2 WHERE user_id=$1", user, jsonstr(hashes))
				return true
			}
		}
		fail(401, "Invalid or already used recovery code")
	}
	step, ok := matchTOTP(a.openMFA(user, str(state["secret"])), str(b["code"]), seconds(), int64(num(state["last_step"])))
	if !ok {
		fail(401, "Invalid or already used authenticator code. Wait for a new code and try again.")
	}
	a.exec("UPDATE user_mfa SET last_step=$2 WHERE user_id=$1", user, step)
	return false
}
func (a *App) loginMFA(user string, b Obj) bool {
	state := a.mfaState(user)
	if num(state["enabled_at"]) == 0 {
		return false
	}
	if str(b["code"]) == "" && str(b["recovery_code"]) == "" {
		return true
	}
	a.verifyMFA(user, state, b)
	return false
}
func (a *App) revokeOtherSessions(user, digest string) {
	a.exec("DELETE FROM tokens WHERE user_id=$1 AND kind='session' AND digest<>$2", user, digest)
}
func (a *App) mfaAPI(r *http.Request, b, who Obj) (Obj, bool) {
	path := r.URL.Path
	if !strings.HasPrefix(path, "/api/auth/mfa") {
		return nil, false
	}
	if str(who["kind"]) != "session" {
		fail(403, "Use an interactive portal session for MFA settings")
	}
	a.principal = who
	user, ws := str(who["user_id"]), str(who["workspace"])
	if path == "/api/auth/mfa" && r.Method == "GET" {
		state := a.first("SELECT enabled_at,recovery FROM user_mfa WHERE user_id=$1", user)
		codes := []string{}
		if state["recovery"] != nil {
			decodeJSON(str(state["recovery"]), &codes)
		}
		return Obj{"data": Obj{"enabled": num(state["enabled_at"]) > 0, "enabled_at": state["enabled_at"], "recovery_codes_remaining": len(codes), "issuer": "Froth AI Gateway"}}, true
	}
	if r.Method != "POST" {
		fail(405, "Use POST")
	}
	mfaRateLimit("settings:" + user)
	a.requirePassword(user, str(b["password"]))
	state := a.mfaState(user)
	if path == "/api/auth/mfa/reset" {
		if who["role"] != "owner" {
			fail(403, "Only the Super Admin can reset another user's MFA")
		}
		if num(state["enabled_at"]) == 0 {
			fail(403, "Enable MFA on your Super Admin account before resetting another user's MFA")
		}
		a.verifyMFA(user, state, b)
		target := required(b["user_id"], "User ID", 200)
		if target == user {
			fail(400, "Use your own MFA settings or a recovery code")
		}
		member := a.first("SELECT role FROM company_members WHERE company_id=$1 AND user_id=$2", who["company_id"], target)
		if member["role"] == nil || member["role"] == "owner" {
			fail(404, "Eligible member not found")
		}
		a.mfaState(target)
		a.exec("DELETE FROM user_mfa WHERE user_id=$1", target)
		a.exec("DELETE FROM tokens WHERE user_id=$1 AND kind='session'", target)
		a.audit(ws, "mfa.admin_reset", target)
		return Obj{"data": Obj{"ok": true}}, true
	}
	switch path {
	case "/api/auth/mfa/setup":
		if num(state["enabled_at"]) > 0 {
			fail(409, "MFA is already enabled. Disable it before enrolling a replacement device.")
		}
		raw := make([]byte, 20)
		if _, e := rand.Read(raw); e != nil {
			panic(e)
		}
		secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
		a.exec("INSERT INTO user_mfa(user_id,pending,pending_expires) VALUES($1,$2,$3) ON CONFLICT(user_id) DO UPDATE SET pending=EXCLUDED.pending,pending_expires=EXCLUDED.pending_expires", user, a.sealMFA(user, secret), seconds()+600)
		email := str(a.first("SELECT email FROM users WHERE id=$1", user)["email"])
		q := url.Values{"secret": {secret}, "issuer": {"Froth AI Gateway"}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}
		uri := "otpauth://totp/" + url.PathEscape("Froth AI Gateway:"+email) + "?" + q.Encode()
		a.audit(ws, "mfa.enrollment_started", user)
		return Obj{"data": Obj{"secret": secret, "otpauth_uri": uri, "expires_in": 600}}, true
	case "/api/auth/mfa/enable":
		if num(state["enabled_at"]) > 0 || num(state["pending_expires"]) <= int(seconds()) || str(state["pending"]) == "" {
			fail(400, "Enrollment expired or unavailable. Start setup again.")
		}
		mfaRateLimit(user)
		step, ok := matchTOTP(a.openMFA(user, str(state["pending"])), str(b["code"]), seconds(), -1)
		if !ok {
			fail(401, "Invalid authenticator code")
		}
		codes, hashes := recoveryCodes(user)
		a.exec("UPDATE user_mfa SET secret=pending,pending='',pending_expires=0,enabled_at=$2,last_step=$3,recovery=$4 WHERE user_id=$1", user, seconds(), step, jsonstr(hashes))
		a.revokeOtherSessions(user, str(who["digest"]))
		a.audit(ws, "mfa.enabled", user)
		return Obj{"data": Obj{"enabled": true, "recovery_codes": codes}}, true
	case "/api/auth/mfa/disable", "/api/auth/mfa/recovery-codes":
		if num(state["enabled_at"]) == 0 {
			fail(409, "MFA is not enabled")
		}
		a.verifyMFA(user, state, b)
		a.revokeOtherSessions(user, str(who["digest"]))
		if strings.HasSuffix(path, "/disable") {
			a.exec("DELETE FROM user_mfa WHERE user_id=$1", user)
			a.audit(ws, "mfa.disabled", user)
			return Obj{"data": Obj{"enabled": false}}, true
		}
		codes, hashes := recoveryCodes(user)
		a.exec("UPDATE user_mfa SET recovery=$2 WHERE user_id=$1", user, jsonstr(hashes))
		a.audit(ws, "mfa.recovery_codes_rotated", user)
		return Obj{"data": Obj{"recovery_codes": codes}}, true
	}
	fail(404, "MFA endpoint not found")
	return nil, false
}
