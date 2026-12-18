package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func (a *App) queryContext() context.Context {
	if a.requestCtx != nil {
		return a.requestCtx
	}
	return context.Background()
}
func (a *App) queryExec(q string, args ...any) (pgconn.CommandTag, error) {
	ctx, cancel := context.WithTimeout(a.queryContext(), 10*time.Second)
	defer cancel()
	if a.tx != nil {
		return a.tx.Exec(ctx, q, args...)
	}
	return a.db.Exec(ctx, q, args...)
}

type scopedRows struct {
	pgx.Rows
	cancel context.CancelFunc
}

func (r *scopedRows) Close() { r.Rows.Close(); r.cancel() }
func (a *App) queryRows(q string, args ...any) (pgx.Rows, error) {
	ctx, cancel := context.WithTimeout(a.queryContext(), 10*time.Second)
	var rows pgx.Rows
	var e error
	if a.tx != nil {
		rows, e = a.tx.Query(ctx, q, args...)
	} else {
		rows, e = a.db.Query(ctx, q, args...)
	}
	if e != nil {
		cancel()
		return nil, e
	}
	return &scopedRows{Rows: rows, cancel: cancel}, nil
}
func transactionalMutation(r *http.Request) bool {
	if r.URL.Path == "/api/flowpolicies/assist" || r.URL.Path == "/api/flowpolicies/preview" {
		return false
	}
	if r.Method != "POST" && r.Method != "PUT" && r.Method != "DELETE" {
		return false
	}
	if strings.HasPrefix(r.URL.Path, "/api/auth/mfa") || r.URL.Path == "/api/auth/login" || r.URL.Path == "/api/auth/join" || r.URL.Path == "/api/auth/signup" || r.URL.Path == "/api/workspaces" && r.Method == "POST" {
		return true
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 2 || parts[0] != "api" {
		return false
	}
	switch parts[1] {
	case "invitations", "providers", "pipelines", "prompts", "guardrails", "services", "routes", "flowpolicies", "extensions", "workers", "upstreams", "keys", "service-access", "platform-tokens":
		return true
	}
	return false
}
func decodeObject(w http.ResponseWriter, r *http.Request, limit int64) Obj {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	decoder := json.NewDecoder(r.Body)
	body := Obj{}
	check := func(e error) {
		var tooLarge *http.MaxBytesError
		if errors.As(e, &tooLarge) {
			fail(413, "Request body exceeds the configured limit")
		}
		fail(400, "Invalid JSON object")
	}
	if e := decoder.Decode(&body); e != nil {
		if errors.Is(e, io.EOF) {
			return body
		}
		check(e)
	}
	if body == nil {
		fail(400, "Expected a JSON object")
	}
	var extra any
	if e := decoder.Decode(&extra); !errors.Is(e, io.EOF) {
		if e != nil {
			check(e)
		}
		fail(400, "Only one JSON object is allowed")
	}
	return body
}
func generationSettings(body Obj) Obj {
	settings := Obj{}
	for _, key := range []string{"max_tokens", "max_completion_tokens", "temperature", "top_p", "seed"} {
		if value, ok := body[key]; ok {
			settings[key] = value
		}
	}
	return settings
}
func setTimingHeaders(w http.ResponseWriter, out Obj, start time.Time) {
	total := float64(time.Since(start).Microseconds()) / 1000
	upstream := 0.0
	for _, span := range arr(obj(obj(out["data"])["frothai"])["spans"]) {
		s := obj(span)
		if name := str(s["name"]); name == "Primary provider" || name == "Fallback provider" {
			if value, ok := s["duration_ms"].(float64); ok {
				upstream += value
			}
		}
	}
	gateway := total - upstream
	if gateway < 0 {
		gateway = 0
	}
	w.Header().Set("Server-Timing", fmt.Sprintf("worker;dur=%.3f, upstream;dur=%.3f, gateway;dur=%.3f", total, upstream, gateway))
}

func mergeResource(old, body Obj) Obj {
	d := clone(old)
	for k, v := range body {
		switch k {
		case "secret_ref", "has_secret", "synthetic", "id", "revision", "version", "versions", "prompt_version":
			continue
		case "messages":
			// The dialog always sends the current field content. A nil or empty
			// messages value means the user edited the plain System template:
			// drop stale stored messages so they cannot override the pasted
			// template with old oversized imported content.
			if v == nil {
				delete(d, k)
				continue
			}
			if arr, ok := v.([]any); ok && len(arr) == 0 {
				delete(d, k)
				continue
			}
		}
		d[k] = v
	}
	for _, key := range []string{"enabled", "cache_enabled", "pricing_enabled", "strip_prefix"} {
		if value, exists := d[key]; exists {
			if _, valid := value.(bool); !valid {
				fail(400, key+" must be true or false")
			}
		}
	}
	return d
}
