package main

import (
	"net/http"
	"strings"
)

const telemetrySchema = `ALTER TABLE tokens ADD COLUMN IF NOT EXISTS revoked_at bigint; CREATE INDEX IF NOT EXISTS events_type_window ON events(workspace,(data::jsonb->>'type'),created DESC,id DESC); CREATE INDEX IF NOT EXISTS events_trace_lookup ON events(workspace,(data::jsonb->>'trace_id')); CREATE INDEX IF NOT EXISTS events_service_window ON events(workspace,(data::jsonb->>'service_id'),created DESC,id DESC);`

func (a *App) earlyAIFailure(w http.ResponseWriter, r *http.Request, code int, message string) {
	if a.worker == nil || a.snapshot == nil || a.requestRecorded || !(r.URL.Path == "/v1/chat/completions" || r.URL.Path == "/v1/embeddings") {
		return
	}
	ws := ""
	for _, resource := range a.snapshot.Resources {
		scope := str(resource["workspace"])
		if ws == "" {
			ws = scope
		} else if scope != ws {
			return
		}
	}
	if ws == "" {
		return
	}
	id, trace := uid("req_"), uid("trace_")
	reason := "AI_REQUEST_REJECTED"
	if code == 401 {
		reason = "AI_AUTH_REQUIRED"
	}
	if code == 403 {
		reason = "AI_ACCESS_DENIED"
	}
	if len(message) > 500 {
		message = message[:500]
	}
	a.serviceDomain = "ai"
	a.event(ws, Obj{"id": id, "trace_id": trace, "node": a.node, "status": code, "operation": strings.TrimPrefix(r.URL.Path, "/v1/"), "request_method": r.Method, "pipeline": "Unresolved request", "error_code": reason, "error_message": message, "duration_ms": 0, "usage_known": false, "cost_status": "no_upstream_charge", "estimated_cost_usd": 0, "timeline": []any{Obj{"stage": "Request validation", "outcome": "blocked", "check": message}}})
	w.Header().Set("X-Froth-Trace-ID", trace)
	w.Header().Set("X-Plac-Trace-ID", trace)
	w.Header().Set("X-Froth-Request-ID", id)
}
