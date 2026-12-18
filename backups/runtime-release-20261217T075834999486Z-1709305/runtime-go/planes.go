package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const workerHeartbeatWindowSeconds int64 = 15

type Bundle struct {
	Domain        string            `json:"domain,omitempty"`
	Schema        int               `json:"schema"`
	Issued        int64             `json:"issued"`
	Expires       int64             `json:"expires"`
	Revision      string            `json:"revision"`
	Resources     []Obj             `json:"resources"`
	Tokens        []Obj             `json:"tokens"`
	Credentials   map[string]string `json:"credentials"`
	indexOnce     sync.Once
	resourceIndex map[string]Obj
	scopeIndex    map[string][]Obj
	routeIndex    map[string][]Obj
	tokenIndex    map[string]Obj
}
type queuedEvent struct {
	Workspace string `json:"workspace"`
	Event     Obj    `json:"event"`
	bytes     int
}
type cacheEntry struct {
	Expires int64
	Data    string
}
type WorkerState struct {
	backendPools               map[string]*backendPoolState
	mu                         sync.Mutex
	spoolMu                    sync.Mutex
	syncMu                     sync.Mutex
	queueBytes                 int
	cacheBytes                 int
	spoolErrors                int
	lastCheckpoint             time.Time
	spoolWrite                 func(string, []byte) error
	bundle                     *Bundle
	queue                      []queuedEvent
	counters                   map[string]int
	cache                      map[string]cacheEntry
	dropped                    int
	domain                     string
	node, base, token, cp, dir string
	client                     *http.Client
}

func decodeJSON(s string, d any) {
	if e := json.Unmarshal([]byte(s), d); e != nil {
		panic(e)
	}
}
func seal(key string, plain []byte) ([]byte, error) {
	k := sha256.Sum256([]byte(key))
	block, e := aes.NewCipher(k[:])
	if e != nil {
		return nil, e
	}
	g, e := cipher.NewGCM(block)
	if e != nil {
		return nil, e
	}
	n := make([]byte, g.NonceSize())
	if _, e = rand.Read(n); e != nil {
		return nil, e
	}
	return g.Seal(n, n, plain, []byte("frothai-v1")), nil
}
func unseal(key string, data []byte) ([]byte, error) {
	k := sha256.Sum256([]byte(key))
	block, e := aes.NewCipher(k[:])
	if e != nil {
		return nil, e
	}
	g, e := cipher.NewGCM(block)
	if e != nil {
		return nil, e
	}
	if len(data) < g.NonceSize() {
		return nil, fmt.Errorf("invalid encrypted data")
	}
	return g.Open(nil, data[:g.NonceSize()], data[g.NonceSize():], []byte("frothai-v1"))
}
func atomicFile(path string, data []byte) error {
	tmp := path + ".tmp"
	f, e := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	if _, e = f.Write(data); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	if e = os.Rename(tmp, path); e != nil {
		return e
	}
	return syncDirectory(filepath.Dir(path))
}
func (a *App) pinWorker() *App {
	a.worker.mu.Lock()
	b := a.worker.bundle
	a.worker.mu.Unlock()
	if b == nil || b.Expires <= seconds() {
		fail(503, "Worker configuration unavailable or lease expired")
	}
	c := *a
	c.snapshot = b
	return &c
}
func (a *App) workerAuth(r *http.Request, admin bool) Obj {
	if admin {
		fail(403, "Management session cannot be used on data plane")
	}
	digest := hash(inferenceCredential(r))
	a.snapshot.prepare()
	if t := a.snapshot.tokenIndex[digest]; t != nil && int64(num(t["expires"])) > seconds() {
		if ws := r.Header.Get("X-Workspace-ID"); ws != "" && ws != str(t["workspace"]) {
			fail(403, "API key belongs to another workspace")
		}
		return clone(t)
	}

	fail(401, "Supply a valid workspace API key")
	return nil
}
func (a *App) quota(id string) int {
	if a.worker == nil {
		return num(a.first("INSERT INTO quotas(id,used) VALUES($1,1) ON CONFLICT(id) DO UPDATE SET used=quotas.used+1 RETURNING used", id)["used"])
	}
	w := a.worker
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.counters) > 10000 {
		suffix := fmt.Sprintf(":%d", seconds()/60)
		for k := range w.counters {
			if !strings.HasSuffix(k, suffix) {
				delete(w.counters, k)
			}
		}
		if len(w.counters) > 10000 {
			fail(503, "Worker rate-counter capacity exceeded")
		}
	}
	w.counters[id]++
	return w.counters[id]
}
func (a *App) readiness(ctx context.Context) Obj {
	if a.draining != nil && a.draining.Load() {
		fail(503, "Node is draining")
	}
	if a.worker != nil {
		w := a.worker
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.bundle == nil || w.bundle.Expires <= seconds() {
			fail(503, "No valid configuration lease")
		}
		return Obj{"data": Obj{"ready": true, "role": a.role, "tool_calling": "openai-functions-v1", "revision": w.bundle.Revision, "lease_expires": w.bundle.Expires, "telemetry_pending": len(w.queue), "telemetry_dropped": w.dropped, "telemetry_spool_errors": w.spoolErrors}}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if e := a.db.Ping(ctx); e != nil {
		fail(503, "Database not ready")
	}
	return Obj{"data": Obj{"ready": true, "role": a.role, "tool_calling": "openai-functions-v1"}}
}
func (a *App) controlInternal(r *http.Request, b Obj) Obj {
	for attempt := 0; attempt < 4; attempt++ {
		var out Obj
		var caught any
		func() { defer func() { caught = recover() }(); out = a.controlSync(r, b) }()
		if caught == nil {
			return out
		}
		if e, ok := caught.(*pgconn.PgError); ok && (e.Code == "40001" || e.Code == "40P01") {
			continue
		}
		panic(caught)
	}
	fail(503, "Configuration sync busy; retry shortly")
	return nil
}
func (a *App) controlSync(r *http.Request, b Obj) Obj {
	if r.URL.Path != "/internal/sync" || r.Method != "POST" {
		fail(404, "Internal endpoint not found")
	}
	id := r.Header.Get("X-Node-ID")
	token := a.workerToken(id)
	if n := a.first("SELECT enabled FROM nodes WHERE id=$1", id); n["enabled"] != nil && !flag(n["enabled"]) {
		fail(403, "Worker disabled")
	}
	if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(r.Header.Get("X-Node-Token"))) != 1 {
		fail(403, "Node identity rejected")
	}
	ctx := r.Context()
	tx, e := a.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if e != nil {
		panic(e)
	}
	defer tx.Rollback(ctx)
	events := arr(b["events"])
	if len(events) > 100 {
		fail(400, "Telemetry batch too large")
	}
	for _, v := range events {
		row := obj(v)
		m := obj(row["event"])
		ws := str(row["workspace"])
		if str(m["id"]) == "" || str(m["type"]) != "request" || len(jsonstr(m)) > 65536 {
			fail(400, "Invalid telemetry event")
		}
		if _, e = tx.Exec(ctx, `INSERT INTO events SELECT $1,$2,$3,$4 WHERE EXISTS(SELECT 1 FROM workspaces WHERE id=$2) ON CONFLICT DO NOTHING`, m["id"], ws, int64(num(m["created"])), jsonstr(m)); e != nil {
			panic(e)
		}
	}
	bundle := Bundle{Schema: 1, Issued: seconds(), Expires: seconds() + 900, Resources: []Obj{}, Tokens: []Obj{}, Credentials: map[string]string{}}
	rows, e := tx.Query(ctx, "SELECT workspace,kind,data FROM resources ORDER BY workspace,kind,id")
	if e != nil {
		panic(e)
	}
	for rows.Next() {
		var ws, kind, data string
		if e = rows.Scan(&ws, &kind, &data); e != nil {
			panic(e)
		}
		m := Obj{}
		decodeJSON(data, &m)
		bundle.Resources = append(bundle.Resources, Obj{"workspace": ws, "kind": kind, "data": m})
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		panic(e)
	}
	// API keys lose serving access when their creator loses workspace membership.
	rows, e = tx.Query(ctx, `SELECT t.digest,t.workspace,t.expires,t.service_domain,t.service_id FROM tokens t JOIN workspaces w ON w.id=t.workspace JOIN company_members cm ON cm.company_id=w.company_id AND cm.user_id=t.user_id WHERE t.kind='api' AND t.expires>$1 AND (cm.role IN ('owner','admin') OR cm.role='developer' AND t.service_id<>'' AND EXISTS(SELECT 1 FROM service_access sa WHERE sa.company_id=w.company_id AND sa.user_id=t.user_id AND sa.service_id=t.service_id AND sa.access='rw')) ORDER BY t.digest`, seconds())
	if e != nil {
		panic(e)
	}
	for rows.Next() {
		var d, ws, domain, serviceID string
		var exp int64
		if e = rows.Scan(&d, &ws, &exp, &domain, &serviceID); e != nil {
			panic(e)
		}
		bundle.Tokens = append(bundle.Tokens, Obj{"digest": d, "workspace": ws, "expires": exp, "kind": "api", "service_domain": domain, "service_id": serviceID})
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		panic(e)
	}
	rows, e = tx.Query(ctx, "SELECT workspace,id,pgp_sym_decrypt(decode(ciphertext,'base64'),$1) FROM secrets ORDER BY workspace,id", a.master)
	if e != nil {
		panic(e)
	}
	for rows.Next() {
		var ws, id, key string
		if e = rows.Scan(&ws, &id, &key); e != nil {
			panic(e)
		}
		bundle.Credentials[ws+":"+id] = key
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		panic(e)
	}
	scope := ""
	if singleCompany() {
		scope = a.companyScope()
	}
	domain := a.workerDomain(id)
	if singleCompany() && domain != "ai" && domain != "api" && domain != "shared" {
		fail(403, "Assign this worker to an AI or API pool first")
	}
	filterBundle(&bundle, domain, scope)
	bundle.Revision = bundleChecksum(&bundle)
	if _, e = tx.Exec(ctx, "INSERT INTO config_revisions SELECT $1,encode(pgp_sym_encrypt($2,$3),'base64'),$4 WHERE NOT EXISTS(SELECT 1 FROM config_revisions WHERE checksum=$1) ON CONFLICT DO NOTHING", bundle.Revision, jsonstr(&bundle), a.master, seconds()); e != nil {
		panic(e)
	}
	base := a.workerEndpoint(id)

	if _, e = tx.Exec(ctx, `INSERT INTO nodes(id,url,region,heartbeat,revision,telemetry_pending) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(id) DO UPDATE SET url=EXCLUDED.url,heartbeat=EXCLUDED.heartbeat,revision=EXCLUDED.revision,telemetry_pending=EXCLUDED.telemetry_pending`, id, base, "local", seconds(), str(b["revision"]), num(b["pending"])); e != nil {
		panic(e)
	}
	if e = tx.Commit(ctx); e != nil {
		panic(e)
	}
	raw, e := seal(token, []byte(jsonstr(&bundle)))
	if e != nil {
		panic(e)
	}
	return Obj{"data": Obj{"envelope": base64.StdEncoding.EncodeToString(raw), "accepted": len(events)}}
}
func (w *WorkerState) syncOnce() error {
	w.syncMu.Lock()
	defer w.syncMu.Unlock()
	w.mu.Lock()
	batch := []queuedEvent{}
	batchBytes := 0
	for _, event := range w.queue {
		size := event.bytes
		if size == 0 {
			size = len(jsonstr(event))
		}
		if len(batch) >= 100 || batchBytes+size > 128*1024 {
			break
		}
		batch = append(batch, event)
		batchBytes += size
	}
	rev := ""
	if w.bundle != nil {
		rev = w.bundle.Revision
	}
	pending := len(w.queue)
	w.mu.Unlock()
	req, e := http.NewRequest("POST", w.cp+"/internal/sync", strings.NewReader(jsonstr(Obj{"revision": rev, "events": batch, "pending": pending})))
	if e != nil {
		return e
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Node-ID", w.node)
	req.Header.Set("X-Node-Token", w.token)
	resp, e := w.client.Do(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("sync status %d", resp.StatusCode)
	}
	out := Obj{}
	if e = json.NewDecoder(io.LimitReader(resp.Body, 16*1024*1024)).Decode(&out); e != nil {
		return e
	}
	enc, e := base64.StdEncoding.DecodeString(str(out["envelope"]))
	if e != nil {
		return e
	}
	raw, e := unseal(w.token, enc)
	if e != nil {
		return e
	}
	var b Bundle
	if e = json.Unmarshal(raw, &b); e != nil {
		return e
	}
	if e = validateBundle(&b); e != nil {
		return e
	}
	if b.Domain != w.domain {
		return fmt.Errorf("worker domain mismatch")
	}
	if num(out["accepted"]) != len(batch) {
		return fmt.Errorf("telemetry acknowledgement mismatch")
	}
	w.mu.Lock()
	previous := w.bundle
	checkpoint := w.lastCheckpoint
	w.mu.Unlock()
	if previous != nil && b.Issued < previous.Issued {
		return fmt.Errorf("snapshot replay")
	}
	// Persist without blocking authentication, quota, cache or readiness locks.
	if previous == nil || previous.Revision != b.Revision || time.Since(checkpoint) >= 30*time.Second {
		if e = atomicFile(filepath.Join(w.dir, "snapshot.enc"), enc); e != nil {
			return e
		}
		checkpoint = time.Now()
	}
	b.prepare()
	w.mu.Lock()
	w.bundle = &b
	w.lastCheckpoint = checkpoint
	w.mu.Unlock()
	return w.acknowledge(batch)
}

func (a *App) forwardInference(ctx context.Context, who, b Obj, operation, target string) Obj {
	nodes := a.rows("SELECT id,url FROM nodes WHERE enabled AND heartbeat>$1 ORDER BY id", seconds()-workerHeartbeatWindowSeconds)
	for _, n := range nodes {
		id := str(n["id"])
		if a.workerDomain(id) == "api" {
			continue
		}
		if target != "" && target != "auto" && target != id {
			continue
		}
		token := a.workerToken(id)
		if token == "" {
			continue
		}
		payload := Obj{"workspace": who["workspace"], "request": b, "operation": operation, "key_id": fallback(who["digest"], "playground")}
		req, e := http.NewRequestWithContext(ctx, "POST", str(n["url"])+"/internal/infer", strings.NewReader(jsonstr(payload)))
		if e != nil {
			panic(e)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Node-Token", token)
		resp, e := a.client.Do(req)
		if e != nil {
			fail(503, "Worker unavailable; request was not replayed")
		}
		defer resp.Body.Close()
		out := Obj{}
		if json.NewDecoder(io.LimitReader(resp.Body, 3*1024*1024)).Decode(&out) != nil {
			fail(502, "Invalid worker response")
		}
		if resp.StatusCode != 200 {
			panic(fault{code: resp.StatusCode, message: fallback(obj(out["error"])["message"], "Worker rejected request"), traceID: resp.Header.Get("X-Plac-Trace-ID")})
		}
		return out
	}
	fail(503, "No healthy worker available")
	return nil
}
func runWorker(token string) {
	dir := fallback(os.Getenv("STATE_DIR"), "/state")
	if e := os.MkdirAll(dir, 0700); e != nil {
		log.Fatal(e)
	}
	w := &WorkerState{domain: os.Getenv("WORKER_DOMAIN"), node: os.Getenv("NODE_ID"), token: token, cp: fallback(os.Getenv("CONTROL_PLANE_URL"), "http://control-plane:8080"), dir: dir, counters: map[string]int{}, cache: map[string]cacheEntry{}, client: gatewayHTTPClient(15 * time.Second)}
	if raw, e := os.ReadFile(filepath.Join(dir, "snapshot.enc")); e == nil {
		if plain, e := unseal(token, raw); e == nil {
			var b Bundle
			if json.Unmarshal(plain, &b) == nil && validateBundle(&b) == nil && b.Domain == w.domain {
				b.prepare()
				w.bundle = &b
				w.lastCheckpoint = time.Now()
			}
		}
	}
	if e := w.loadTelemetry(); e != nil {
		log.Fatal("cannot initialize telemetry spool: ", e)
	}

	a := &App{node: w.node, role: "data-plane", secret: token, worker: w, client: &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	a.client = providerClient()
	go func() {
		for {
			if e := w.syncOnce(); e != nil {
				log.Printf("control-plane sync unavailable: %v", e)
			}
			time.Sleep(2 * time.Second)
		}
	}()
	serve(a)
}

// Explicit rejection responses may use an approved fallback; timeouts and transport
// errors have ambiguous acceptance and must never trigger an automatic replay.
type providerHTTPError int

func (e providerHTTPError) Error() string { return fmt.Sprintf("provider HTTP %d", e) }
func safeFallback(err error) bool {
	e, ok := err.(providerHTTPError)
	return ok && (e == 429 || e == 503)
}

func (a *App) visibleNodes() []Obj {
	nodes := []Obj{}
	for _, node := range a.rows("SELECT * FROM nodes ORDER BY id") {
		if a.role != "control-plane" || a.workerKnown(str(node["id"])) {
			nodes = append(nodes, node)
		}
	}
	return nodes
}
