package main

import (
	"net/http"
	"strings"
	"sync"
	"time"
)

type loginBucket struct {
	tokens float64
	last   time.Time
}

var loginGate = struct {
	sync.Mutex
	clients map[string]loginBucket
}{clients: map[string]loginBucket{}}

func authRateLimit(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || (r.URL.Path != "/api/auth/login" && r.URL.Path != "/api/auth/signup" && r.URL.Path != "/api/auth/join" && !strings.HasPrefix(r.URL.Path, "/api/auth/mfa")) {
		return
	}
	now := time.Now()
	key := flowClient(r)
	loginGate.Lock()
	defer loginGate.Unlock()
	b, exists := loginGate.clients[key]
	if !exists {
		if len(loginGate.clients) >= 10000 {
			for id, old := range loginGate.clients {
				if now.Sub(old.last) > 10*time.Minute {
					delete(loginGate.clients, id)
				}
			}
			if len(loginGate.clients) >= 10000 {
				w.Header().Set("Retry-After", "12")
				fail(429, "Authentication rate limit capacity reached")
			}
		}
		b = loginBucket{tokens: 20, last: now}
	}
	b.tokens += now.Sub(b.last).Seconds() * 5 / 60
	if b.tokens > 20 {
		b.tokens = 20
	}
	b.last = now
	if b.tokens < 1 {
		loginGate.clients[key] = b
		w.Header().Set("Retry-After", "12")
		fail(429, "Too many authentication attempts; wait and try again")
	}
	b.tokens--
	loginGate.clients[key] = b
}
