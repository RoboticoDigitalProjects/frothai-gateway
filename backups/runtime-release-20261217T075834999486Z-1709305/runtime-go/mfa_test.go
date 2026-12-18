package main

import (
	"context"
	"encoding/base32"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

func TestTOTPStandardVectors(t *testing.T) {
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	for _, v := range []struct {
		ts   int64
		code string
	}{{59, "94287082"}, {1111111109, "07081804"}, {1111111111, "14050471"}, {1234567890, "89005924"}, {2000000000, "69279037"}, {20000000000, "65353130"}} {
		if got := totpCode(secret, v.ts/30, 8); got != v.code {
			t.Fatalf("RFC 6238 vector %d: %s", v.ts, got)
		}
	}
	now := int64(1234567890)
	code := totpCode(secret, now/30, 6)
	if step, ok := matchTOTP(secret, code, now, -1); !ok || step != now/30 {
		t.Fatal("current step rejected")
	}
	if _, ok := matchTOTP(secret, code, now, now/30); ok {
		t.Fatal("replayed step accepted")
	}
	for _, bad := range []string{"12345", "1234567", "abcdef", "１２３４５６", ""} {
		if _, ok := matchTOTP(secret, bad, now, -1); ok {
			t.Fatal("invalid code accepted")
		}
	}
	if _, ok := matchTOTP(secret, totpCode(secret, now/30-2, 6), now, -1); ok {
		t.Fatal("expired code accepted")
	}
	if _, ok := matchTOTP(secret, totpCode(secret, now/30+1, 6), now, -1); !ok {
		t.Fatal("allowed clock skew rejected")
	}
}
func TestMFASeedAndRecoveryIsolation(t *testing.T) {
	a := App{master: strings.Repeat("a", 64)}
	seed := "JBSWY3DPEHPK3PXP"
	encrypted := a.sealMFA("alice", seed)
	if strings.Contains(encrypted, seed) || a.openMFA("alice", encrypted) != seed {
		t.Fatal("seed encryption failed")
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("seed decrypted under another account")
			}
		}()
		a.openMFA("bob", encrypted)
	}()
	codes, hashes := recoveryCodes("alice")
	seen := map[string]bool{}
	for i, code := range codes {
		if len(code) != 26 || seen[code] || hashes[i] == code || hashes[i] != recoveryHash("alice", code) || hashes[i] == recoveryHash("bob", code) {
			t.Fatal("unsafe recovery code")
		}
		seen[code] = true
	}
}
func resetMFATestLimits() {
	mfaGate.Lock()
	mfaGate.clients = map[string]loginBucket{}
	mfaGate.Unlock()
	loginGate.Lock()
	loginGate.clients = map[string]loginBucket{}
	loginGate.Unlock()
}
func TestMFAAccountLimiter(t *testing.T) {
	resetMFATestLimits()
	for i := 0; i < 5; i++ {
		mfaRateLimit("limited")
	}
	mustFault(t, 429, func() { mfaRateLimit("limited") })
	mfaRateLimit("other")
	resetMFATestLimits()
}

// Run only against a dedicated disposable PostgreSQL database, never application data.
func TestMFAHTTPIntegration(t *testing.T) {
	dsn := os.Getenv("MFA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MFA_TEST_DATABASE_URL to disposable froth_mfa_test database")
	}
	u, e := url.Parse(dsn)
	if e != nil || u.Path != "/froth_mfa_test" {
		t.Fatal("refusing database other than froth_mfa_test")
	}
	t.Setenv("SINGLE_COMPANY_MODE", "true")
	t.Setenv("AI_ONLY_MODE", "true")
	pool, e := pgxpool.New(context.Background(), dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	schema := `CREATE TABLE users(id text primary key,email text unique,password text,name text);
 CREATE TABLE workspaces(id text primary key,owner text,name text,company_id text);
 CREATE TABLE companies(id text primary key,name text,created bigint);
 CREATE TABLE company_members(company_id text,user_id text,role text,primary key(company_id,user_id));
 CREATE TABLE workspace_members(workspace_id text,user_id text,primary key(workspace_id,user_id));
 CREATE TABLE service_access(company_id text,user_id text,service_id text,service_type text,access text);
 CREATE TABLE tokens(digest text primary key,user_id text,workspace text,kind text,name text,expires bigint,created bigint,service_domain text default 'ai',service_id text default '');
 CREATE TABLE events(id text primary key,workspace text,created bigint,data text);
 CREATE TABLE invitations(digest text primary key,company_id text,email text,role text,workspaces text,expires bigint,created bigint);
 CREATE TABLE deployment_settings(id text primary key,value text);`
	if _, e = pool.Exec(context.Background(), schema+mfaSchema); e != nil {
		t.Fatal(e)
	}
	a := &App{db: pool, master: strings.Repeat("m", 64), role: "control-plane", node: "control-plane"}
	a.exec("INSERT INTO companies VALUES('co','Test',0); INSERT INTO workspaces VALUES('ws','owner','Test','co'); INSERT INTO deployment_settings VALUES('company_scope','ws')")
	password := "test-password-for-mfa-only"
	pw, _ := bcrypt.GenerateFromPassword([]byte(password), 4)
	for _, role := range []string{"owner", "viewer", "admin"} {
		a.exec("INSERT INTO users VALUES($1,$2,$3,$1)", role, role+"@example.test", string(pw))
		a.exec("INSERT INTO company_members VALUES('co',$1,$1)", role)
		a.exec("INSERT INTO workspace_members VALUES('ws',$1)", role)
	}
	owner := a.token("owner", "ws", "session", "Test")
	other := a.token("owner", "ws", "session", "Other")
	viewer := a.token("viewer", "ws", "session", "Test")
	admin := a.token("admin", "ws", "session", "Test")
	platform := uid("platform_")
	a.exec("INSERT INTO tokens(digest,user_id,workspace,kind,name,expires,created) VALUES($1,'owner','ws','platform','Test',$2,0)", hash(platform), seconds()+3600)
	apiKey := a.token("owner", "ws", "api", "Test")
	call := func(path, method, token string, b Obj) (*httptest.ResponseRecorder, Obj) {
		resetMFATestLimits()
		r := httptest.NewRequest(method, "https://gateway.example.test"+path, strings.NewReader(jsonstr(b)))
		r.Header.Set("Origin", "https://gateway.example.test")
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		out := Obj{}
		if e := json.Unmarshal(w.Body.Bytes(), &out); e != nil {
			t.Fatal(e)
		}
		return w, out
	}
	expect := func(w *httptest.ResponseRecorder, status int) {
		t.Helper()
		if w.Code != status {
			t.Fatalf("HTTP %d expected %d: %s", w.Code, status, w.Body.String())
		}
	}
	w, out := call("/api/auth/mfa", "GET", owner, nil)
	expect(w, 200)
	if flag(out["enabled"]) {
		t.Fatal("MFA should start disabled")
	}
	for _, token := range []string{platform, apiKey} {
		w, _ = call("/api/auth/mfa", "GET", token, nil)
		expect(w, 403)
	}
	w, _ = call("/api/auth/mfa/setup", "POST", owner, Obj{"password": "wrong"})
	expect(w, 401)
	w, out = call("/api/auth/mfa/setup", "POST", owner, Obj{"password": password})
	expect(w, 200)
	seed := str(out["secret"])
	if seed == "" || !strings.HasPrefix(str(out["otpauth_uri"]), "otpauth://totp/") {
		t.Fatal("missing enrollment")
	}
	w, _ = call("/api/auth/mfa/enable", "POST", owner, Obj{"password": password, "code": "bad"})
	expect(w, 401)
	a.exec("UPDATE user_mfa SET pending_expires=0 WHERE user_id='owner'")
	w, _ = call("/api/auth/mfa/enable", "POST", owner, Obj{"password": password, "code": totpCode(seed, seconds()/30, 6)})
	expect(w, 400)
	w, out = call("/api/auth/mfa/setup", "POST", owner, Obj{"password": password})
	expect(w, 200)
	seed = str(out["secret"])
	w, out = call("/api/auth/mfa/enable", "POST", owner, Obj{"password": password, "code": totpCode(seed, seconds()/30, 6)})
	expect(w, 200)
	codes := stringArray(out["recovery_codes"])
	if len(codes) != 10 {
		t.Fatal("missing recovery codes")
	}
	if a.first("SELECT digest FROM tokens WHERE digest=$1", hash(other))["digest"] != nil {
		t.Fatal("other session not revoked")
	}
	if a.first("SELECT digest FROM tokens WHERE digest=$1", hash(apiKey))["digest"] == nil {
		t.Fatal("AI key incorrectly revoked")
	}
	stored := a.first("SELECT * FROM user_mfa WHERE user_id='owner'")
	if strings.Contains(jsonstr(stored), seed) || strings.Contains(jsonstr(stored), codes[0]) {
		t.Fatal("plaintext seed/recovery code persisted")
	}
	w, out = call("/api/auth/login", "POST", "", Obj{"email": "owner@example.test", "password": password})
	expect(w, 200)
	if !flag(out["mfa_required"]) || out["token"] != nil || len(w.Result().Cookies()) != 0 {
		t.Fatal("password-only login created a session")
	}
	w, _ = call("/api/auth/login", "POST", "", Obj{"email": "owner@example.test", "password": password, "code": totpCode(seed, seconds()/30, 6)})
	expect(w, 401)
	a.exec("UPDATE user_mfa SET last_step=-1 WHERE user_id='owner'")
	w, out = call("/api/auth/login", "POST", "", Obj{"email": "owner@example.test", "password": password, "code": totpCode(seed, seconds()/30, 6)})
	expect(w, 200)
	if out["token"] == nil || len(w.Result().Cookies()) != 1 || !w.Result().Cookies()[0].HttpOnly || !w.Result().Cookies()[0].Secure {
		t.Fatal("verified login did not set secure session")
	}
	w, _ = call("/api/auth/login", "POST", "", Obj{"email": "owner@example.test", "password": password, "recovery_code": codes[0]})
	expect(w, 200)
	w, _ = call("/api/auth/login", "POST", "", Obj{"email": "owner@example.test", "password": password, "recovery_code": codes[0]})
	expect(w, 401)
	// A join invitation must not bypass the existing member's second factor.
	a.exec("INSERT INTO invitations VALUES($1,'co','owner@example.test','developer','[]',$2,0)", hash("invite"), seconds()+3600)
	w, out = call("/api/auth/join", "POST", "", Obj{"token": "invite", "email": "owner@example.test", "password": password})
	expect(w, 200)
	if !flag(out["mfa_required"]) || a.first("SELECT digest FROM invitations WHERE digest=$1", hash("invite"))["digest"] == nil {
		t.Fatal("invitation bypassed MFA or was consumed before verification")
	}
	// Concurrent replay of one recovery code yields exactly one valid session.
	resetMFATestLimits()
	var wg sync.WaitGroup
	statuses := make(chan int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest("POST", "https://gateway.example.test/api/auth/login", strings.NewReader(jsonstr(Obj{"email": "owner@example.test", "password": password, "recovery_code": codes[1]})))
			w := httptest.NewRecorder()
			a.ServeHTTP(w, r)
			statuses <- w.Code
		}()
	}
	wg.Wait()
	close(statuses)
	successes := 0
	for code := range statuses {
		if code == 200 {
			successes++
		} else if code != 401 {
			t.Fatalf("unexpected concurrent status %d", code)
		}
	}
	if successes != 1 {
		t.Fatal("recovery code replay was not atomic")
	}
	w, out = call("/api/auth/mfa/setup", "POST", viewer, Obj{"password": password})
	expect(w, 200)
	viewerSeed := str(out["secret"])
	w, _ = call("/api/auth/mfa/enable", "POST", viewer, Obj{"password": password, "code": totpCode(viewerSeed, seconds()/30, 6)})
	expect(w, 200)
	w, _ = call("/api/auth/mfa/reset", "POST", admin, Obj{"password": password, "user_id": "viewer"})
	expect(w, 403)
	w, _ = call("/api/auth/mfa/reset", "POST", owner, Obj{"password": password, "recovery_code": codes[2], "user_id": "viewer"})
	expect(w, 200)
	w, _ = call("/api/auth/mfa", "GET", viewer, nil)
	expect(w, 401)
	w, out = call("/api/auth/mfa/recovery-codes", "POST", owner, Obj{"password": password, "recovery_code": codes[3]})
	expect(w, 200)
	newCodes := stringArray(out["recovery_codes"])
	w, _ = call("/api/auth/login", "POST", "", Obj{"email": "owner@example.test", "password": password, "recovery_code": codes[4]})
	expect(w, 401)
	w, _ = call("/api/auth/mfa/disable", "POST", owner, Obj{"password": password, "recovery_code": newCodes[0]})
	expect(w, 200)
	w, out = call("/api/auth/login", "POST", "", Obj{"email": "owner@example.test", "password": password})
	expect(w, 200)
	if out["token"] == nil {
		t.Fatal("disabled MFA still blocks login")
	}
	for _, event := range a.rows("SELECT data FROM events") {
		if strings.Contains(str(event["data"]), seed) || strings.Contains(str(event["data"]), password) || strings.Contains(str(event["data"]), codes[0]) {
			t.Fatal("audit event leaked MFA material")
		}
	}
	w, _ = call("/api/auth/mfa/setup", "POST", str(out["token"]), Obj{"password": password})
	expect(w, 200)
	// Existing cookie CSRF protection must also apply to MFA mutation endpoints.
	r := httptest.NewRequest("POST", "https://gateway.example.test/api/auth/mfa/setup", strings.NewReader(jsonstr(Obj{"password": password})))
	r.AddCookie(&http.Cookie{Name: "frothai_ai_session", Value: str(out["token"])})
	w = httptest.NewRecorder()
	a.ServeHTTP(w, r)
	expect(w, 403)
}
