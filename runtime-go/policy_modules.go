package main

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

func policyModules(raw, out Obj) {
	if raw["auth"]!=nil{if _,ok:=raw["auth"].(map[string]any);!ok{fail(400,"Auth must be an object")}}
 auth := obj(raw["auth"])
	if len(auth) > 0 {
		mode := str(auth["mode"])
		if mode != "none" && mode != "api_key" && mode != "basic" && mode != "jwt" {
			fail(400, "Unsupported authentication mode")
		}
		clean := Obj{"mode": mode}
		if mode == "jwt" {
			algorithm := str(auth["algorithm"])
			if algorithm != "HS256" && algorithm != "RS256" {
				fail(400, "JWT supports HS256 or RS256")
			}
			clean["algorithm"] = algorithm
			clean["issuer"] = required(auth["issuer"], "JWT issuer", 500)
			clean["audience"] = required(auth["audience"], "JWT audience", 200)
			if algorithm == "RS256" {
				u, e := url.Parse(str(auth["jwks_url"]))
				if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
					fail(400, "JWKS requires an HTTPS URL without credentials or query")
				}
				clean["jwks_url"] = u.String()
			}
		}
		clean["secret_ref"] = auth["secret_ref"]
		out["auth"] = clean
	}
	for _, stage := range []string{"request_query", "request_body", "response_body", "response_query"} {
		if raw[stage] == nil {
			continue
		}
		m, ok := raw[stage].(map[string]any)
		if !ok || len(m) > 32 {
			fail(400, "Transform stages accept at most 32 fields")
		}
		clean := Obj{}
		for k, v := range m {
			if k == "" || len(k) > 128 || strings.ContainsAny(k, "\r\n\x00") {
				fail(400, "Invalid transform field")
			}
			if (stage == "request_query" || stage == "response_query") && v != nil {
				if _, ok := v.(string); !ok {
					fail(400, "URL parameter values must be text")
				}
			}
			if len(jsonstr(v)) > 8192 {
				fail(400, "Transform value too large")
			}
			clean[k] = v
		}
		out[stage] = clean
	}
	if raw["restrict"] != nil {
		r,valid := raw["restrict"].(map[string]any);if !valid {fail(400,"Restrictions must be an object")}
		clean := Obj{}
		for k, v := range r {
			switch k {
			case "allow_cidrs", "deny_cidrs", "deny_paths", "deny_agents":
			default:
				fail(400, "Unsupported restriction")
			}
			list, ok := v.([]any)
			if !ok || len(list) > 32 {
				fail(400, "Use at most 32 restriction rules")
			}
			values := []any{}
			for _, v := range list {
				s, ok := v.(string)
				if !ok || len(s) > 256 {
					fail(400, "Restriction rules must be short strings")
				}
				if strings.HasSuffix(k, "cidrs") {
					if _, _, e := net.ParseCIDR(s); e != nil {
						fail(400, "IP rules must be CIDR ranges")
					}
				} else {
					if _, e := regexp.Compile(s); e != nil {
						fail(400, "Invalid RE2 restriction pattern")
					}
				}
				values = append(values, s)
			}
			clean[k] = values
		}
		out["restrict"] = clean
	}
}
func (a *App) policySecrets(ws, id string, version int, raw, config, old Obj) {
	auth := obj(config["auth"])
	if len(auth) == 0 {
		return
	}
	input := obj(raw["auth"])
	mode := str(auth["mode"])
	secrets := Obj{}
	prior := obj(obj(old["config"])["auth"])
	for _, v := range arr(old["versions"]) {
		candidate := obj(obj(obj(v)["config"])["auth"])
		if candidate["secret_ref"] == input["secret_ref"] && str(candidate["secret_ref"]) != "" {
			prior = candidate
		}
	}
	if prior["mode"] == auth["mode"] {
		if value := a.credential(ws, str(prior["secret_ref"])); value != "" {
			json.Unmarshal([]byte(value), &secrets)
		}
	}
	switch mode {
	case "api_key":
		if input["api_keys"] != nil {
			list := arr(input["api_keys"])
			if len(list) < 1 || len(list) > 32 {
				fail(400, "Configure 1–32 API credentials")
			}
			hashes := []any{}
			for _, raw := range list {
				k := obj(raw)
				key := required(k["key"], "API key", 512)
				if len(key) < 24 {
					fail(400, "Use API keys of at least 24 characters")
				}
				hashes = append(hashes, Obj{"label": required(k["label"], "Key label", 100), "digest": hash(key)})
			}
			secrets["api_keys"] = hashes
		}
		if len(arr(secrets["api_keys"])) == 0 {
			fail(400, "Configure API credentials in the Auth module")
		}
		labels := []any{}
		for _, k := range arr(secrets["api_keys"]) {
			labels = append(labels, obj(k)["label"])
		}
		auth["credential_labels"] = labels
	case "basic":
		if input["users"] != nil {
			users := arr(input["users"])
			if len(users) < 1 || len(users) > 32 {
				fail(400, "Configure 1–32 Basic users")
			}
			stored := []any{}
			seen := map[string]bool{}
			for _, v := range users {
				u := obj(v)
				name := required(u["username"], "Username", 100)
				if seen[name] {
					fail(400, "Duplicate Basic username")
				}
				seen[name] = true
				password := str(u["password"])
				encoded := ""
				if password == "" {
					for _, p := range arr(secrets["users"]) {
						if obj(p)["username"] == name {
							encoded = str(obj(p)["hash"])
						}
					}
				} else {
					if len(password) < 12 || len(password) > 72 {
						fail(400, "Basic passwords must be 12–72 bytes")
					}
					h, e := bcrypt.GenerateFromPassword([]byte(password), 12)
					if e != nil {
						fail(400, "Password cannot be hashed")
					}
					encoded = string(h)
				}
				if encoded == "" {
					fail(400, "Password required for new Basic user")
				}
				stored = append(stored, Obj{"username": name, "hash": encoded})
			}
			secrets["users"] = stored
		}
		if len(arr(secrets["users"])) == 0 {
			fail(400, "Configure Basic users")
		}
		names := []any{}
		for _, u := range arr(secrets["users"]) {
			names = append(names, obj(u)["username"])
		}
		auth["usernames"] = names
	case "jwt":
		if auth["algorithm"] == "HS256" {
			if key := str(input["shared_secret"]); key != "" {
				if len(key) < 32 || len(key) > 4096 {
					fail(400, "HS256 secret must be 32–4096 bytes")
				}
				secrets["shared_secret"] = key
			}
			if str(secrets["shared_secret"]) == "" {
				fail(400, "HS256 shared secret required")
			}
		}
	case "none":
		delete(auth, "secret_ref")
		return
	}
	ref := id + "_v" + str(version)
	cipher := a.first("SELECT encode(pgp_sym_encrypt($1,$2),'base64') AS value", jsonstr(secrets), a.master)["value"]
	a.exec("INSERT INTO secrets VALUES($1,$2,$3)", ref, ws, cipher)
	auth["secret_ref"] = ref
}
func (a *App) moduleAuth(r *http.Request, ws string, config Obj) Obj {
	auth := obj(config["auth"])
	mode := str(auth["mode"])
	who := Obj{"workspace": ws, "digest": "public:" + flowClient(r)}
	if mode == "none" || mode == "" {
		return who
	}
	secrets := Obj{}
	if json.Unmarshal([]byte(a.credential(ws, str(auth["secret_ref"]))), &secrets) != nil {
		fail(503, "Authentication credential version unavailable")
	}
	switch mode {
	case "api_key":
		raw := r.Header.Get("X-API-Key")
		if raw == "" {
			raw = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		}
		digest := hash(raw)
		for _, v := range arr(secrets["api_keys"]) {
			k := obj(v)
			if subtle.ConstantTimeCompare([]byte(digest), []byte(str(k["digest"]))) == 1 {
				who["digest"] = digest
				who["auth_label"] = k["label"]
				return who
			}
		}
		fail(401, "Missing or invalid API key")
	case "basic":
 if a.quota("basic-attempts:"+ws+":"+str(auth["secret_ref"])+":"+flowClient(r)+":"+str(seconds()/60))>120{fail(429,"Basic authentication attempt limit exceeded") }
		name, password, ok := r.BasicAuth()
		if !ok {
			fail(401, "HTTP Basic authentication required")
		}
		for _, v := range arr(secrets["users"]) {
			u := obj(v)
			if u["username"] == name && bcrypt.CompareHashAndPassword([]byte(str(u["hash"])), []byte(password)) == nil {
				who["digest"] = hash(name)
				return who
			}
		}
		fail(401, "Invalid Basic credentials")
	case "jwt":
		raw := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if len(raw) > 16384 {
			fail(401, "JWT exceeds size limit")
		}
		parser := jwt.NewParser(jwt.WithValidMethods([]string{str(auth["algorithm"])}), jwt.WithExpirationRequired(), jwt.WithIssuer(str(auth["issuer"])), jwt.WithAudience(str(auth["audience"])), jwt.WithLeeway(5*time.Second))
		token, e := parser.Parse(raw, func(t *jwt.Token) (any, error) {
			if auth["algorithm"] == "HS256" {
				return []byte(str(secrets["shared_secret"])), nil
			}
			kid, _ := t.Header["kid"].(string)
			return a.jwksKey(r.Context(), str(auth["jwks_url"]), kid)
		})
		if e != nil || !token.Valid {
			fail(401, "JWT signature or required claims are invalid")
		}
		who["digest"] = hash(raw)
		return who
	}
	fail(503, "Invalid authentication configuration")
	return nil
}

type jwksEntry struct {
	keys          map[string]*rsa.PublicKey
	expires, last int64
}

var jwksCache = struct {
	sync.Mutex
	items map[string]jwksEntry
}{items: map[string]jwksEntry{}}

func (a *App) jwksKey(ctx context.Context, address, kid string) (*rsa.PublicKey, error) {
	if kid == "" || len(kid) > 200 {
		return nil, context.Canceled
	}
	jwksCache.Lock()
	entry := jwksCache.items[address]
	now := seconds()
	if entry.expires > now && entry.keys[kid] != nil {
		key := entry.keys[kid]
		jwksCache.Unlock()
		return key, nil
	}
	if now-entry.last < 30 {
		jwksCache.Unlock()
		return nil, context.Canceled
	}
	if len(jwksCache.items) >= 128 {
		for k, v := range jwksCache.items {
			if v.expires <= now {
				delete(jwksCache.items, k)
			}
		}
		if len(jwksCache.items) >= 128 {
			jwksCache.Unlock()
			return nil, context.Canceled
		}
	}
	entry.last = now
	jwksCache.items[address] = entry
	jwksCache.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", address, nil)
	resp, e := a.client.Do(req)
	if e != nil {
		return nil, e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, context.Canceled
	}
	doc := Obj{}
	if json.NewDecoder(io.LimitReader(resp.Body, 262144)).Decode(&doc) != nil || len(arr(doc["keys"])) > 64 {
		return nil, context.Canceled
	}
	keys := map[string]*rsa.PublicKey{}
	for _, v := range arr(doc["keys"]) {
		j := obj(v)
		if j["kty"] != "RSA" || str(j["use"]) != "" && j["use"] != "sig" || str(j["alg"]) != "" && j["alg"] != "RS256" {
			continue
		}
		n, e1 := base64.RawURLEncoding.DecodeString(str(j["n"]))
		eb, e2 := base64.RawURLEncoding.DecodeString(str(j["e"]))
		if e1 != nil || e2 != nil || len(n) < 256 || len(n) > 1024 || len(eb) > 4 {
			continue
		}
		exponent := 0
		for _, b := range eb {
			exponent = exponent*256 + int(b)
		}
		if exponent < 3 || exponent%2 == 0 {
			continue
		}
		keys[str(j["kid"])] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: exponent}
	}
	jwksCache.Lock()
	jwksCache.items[address] = jwksEntry{keys: keys, expires: now + 300, last: now}
	jwksCache.Unlock()
	if keys[kid] == nil {
		return nil, context.Canceled
	}
	return keys[kid], nil
}
func enforceRestrictions(r *http.Request, config Obj) {
	rules := obj(config["restrict"])
	ip := net.ParseIP(r.Header.Get("X-Real-IP"))
	if ip == nil {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		ip = net.ParseIP(host)
	}
	for _, kind := range []string{"allow_cidrs", "deny_cidrs"} {
		list := arr(rules[kind])
		matched := false
		for _, v := range list {
			_, block, e := net.ParseCIDR(str(v))
			if e == nil && block.Contains(ip) {
				matched = true
			}
		}
		if kind == "allow_cidrs" && len(list) > 0 && !matched || kind == "deny_cidrs" && matched {
			fail(403, "IP restriction blocked the request")
		}
	}
	for _, kind := range []string{"deny_paths", "deny_agents"} {
		value := r.URL.Path
		if kind == "deny_agents" {
			value = r.UserAgent()
		}
		if len(value) > 8192 {
			value = value[:8192]
		}
		for _, pattern := range arr(rules[kind]) {
			if matched, _ := regexp.MatchString(str(pattern), value); matched {
				fail(403, "Request restriction blocked the request")
			}
		}
	}
}
func transformJSON(body []byte, changes Obj, contentType, encoding string) []byte {
	if len(changes) == 0 {
		return body
	}
	if !strings.Contains(strings.ToLower(contentType), "application/json") || encoding != "" && encoding != "identity" {
		fail(502, "Body transformation requires uncompressed JSON")
	}
	value := Obj{}
	if json.Unmarshal(body, &value) != nil || value == nil {
		fail(502, "Body transformation requires a JSON object")
	}
	for k, v := range changes {
		if v == nil {
			delete(value, k)
		} else {
			value[k] = v
		}
	}
	out, e := json.Marshal(value)
	if e != nil {
		fail(502, "Cannot encode transformed JSON")
	}
	return out
}
func transformQuery(u *url.URL, changes Obj) {
	q := u.Query()
	for k, v := range changes {
		if v == nil {
			q.Del(k)
		} else {
			q.Set(k, str(v))
		}
	}
	u.RawQuery = q.Encode()
}
func transformRequest(r *http.Request, config Obj) {
	transformQuery(r.URL, obj(config["request_query"]))
	if len(obj(config["request_body"])) == 0 {
		return
	}
	raw, e := io.ReadAll(io.LimitReader(r.Body, 262145))
	if e != nil || len(raw) > 262144 {
		fail(413, "Request body exceeds transform limit")
	}
	raw = transformJSON(raw, obj(config["request_body"]), r.Header.Get("Content-Type"), r.Header.Get("Content-Encoding"))
	r.Body = io.NopCloser(bytes.NewReader(raw))
	r.ContentLength = int64(len(raw))
}
