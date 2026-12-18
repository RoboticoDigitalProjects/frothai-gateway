package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type eventQuery struct {
	where    string
	args     []any
	from, to int64
}

func (a *App) telemetryQuery(r *http.Request, ws string, who Obj) eventQuery {
	q := r.URL.Query()
	now := seconds()
	out := eventQuery{where: "workspace=$1", args: []any{ws}, from: now - 86400, to: now}
	for name, target := range map[string]*int64{"from": &out.from, "to": &out.to} {
		if q.Get(name) != "" {
			n, e := strconv.ParseInt(q.Get(name), 10, 64)
			if e != nil || n < 0 {
				fail(400, "Invalid time boundary")
			}
			*target = n
		}
	}
	if out.from > out.to || out.to-out.from > 366*86400 {
		fail(400, "Choose a time window of at most 366 days")
	}
	add := func(expr string, value any) {
		out.args = append(out.args, value)
		out.where += " AND " + fmt.Sprintf(expr, len(out.args))
	}
	add("created >= $%d", out.from)
	add("created <= $%d", out.to)
	if !platformAdmin(who) {
		ids := []string{}
		for _, g := range a.grants(who) {
			ids = append(ids, str(g["service_id"]))
		}
		add("data::jsonb->>'service_id'=ANY($%d::text[])", ids)
	}
	domain := q.Get("service_type")
	if domain == "" && aiOnly() {
		domain = "ai"
	}
	if domain != "" {
		if domain != "ai" && domain != "api" {
			fail(400, "Invalid service type")
		}
		add("COALESCE(data::jsonb->>'service_type','ai')=$%d", domain)
	}
	for _, name := range []string{"service_id", "pipeline", "model", "node", "key_label", "cache", "trace_id", "actor", "action"} {
		value := q.Get(name)
		if value != "" {
			if len(value) > 200 {
				fail(400, "Filter value too long")
			}
			add("data::jsonb->>'"+name+"'=$%d", value)
		}
	}
	eventType := q.Get("type")
	if eventType != "" && eventType != "all" && eventType != "request" && eventType != "audit" {
		fail(400, "Invalid event type")
	}
	if strings.HasSuffix(r.URL.Path, "analytics") {
		eventType = "request"
	}
	if eventType != "" && eventType != "all" {
		if eventType != "request" && eventType != "audit" {
			fail(400, "Invalid event type")
		}
		add("data::jsonb->>'type'=$%d", eventType)
	}
	switch status := q.Get("status"); status {
	case "":
	case "errors":
		out.where += " AND (data::jsonb->>'status')::int>=400"
	case "success":
		out.where += " AND (data::jsonb->>'status')::int BETWEEN 200 AND 399"
	case "blocked":
		out.where += " AND (data::jsonb->>'status')::int=403"
	default:
		n, e := strconv.Atoi(status)
		if e != nil || n < 100 || n > 599 {
			fail(400, "Invalid HTTP status")
		}
		add("(data::jsonb->>'status')::int=$%d", n)
	}
	if value := q.Get("min_ms"); value != "" {
		n, e := strconv.ParseFloat(value, 64)
		if e != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n > 86400000 {
			fail(400, "Invalid duration filter")
		}
		add("(data::jsonb->>'duration_ms')::double precision >= $%d", n)
	}
	if value := q.Get("q"); value != "" {
		if len(value) > 200 {
			fail(400, "Search is limited to 200 characters")
		}
		add("concat_ws(' ',data::jsonb->>'trace_id',data::jsonb->>'id',data::jsonb->>'pipeline',data::jsonb->>'model',data::jsonb->>'provider',data::jsonb->>'error_code',data::jsonb->>'actor',data::jsonb->>'action',data::jsonb->>'entity') ILIKE $%d", "%"+value+"%")
	}
	return out
}
func (a *App) telemetryAPI(r *http.Request, ws string, who Obj) Obj {
	if r.Method != "GET" {
		fail(405, "Use GET")
	}
	query := a.telemetryQuery(r, ws, who)
	q := r.URL.Query()
	if r.URL.Path == "/api/events" {
		limit := 50
		if q.Get("limit") != "" {
			n, e := strconv.Atoi(q.Get("limit"))
			if e != nil || n < 1 || n > 500 {
				fail(400, "Limit must be 1–500")
			}
			limit = n
		}
		total := a.first("SELECT count(*) AS count FROM events WHERE "+query.where, query.args...)["count"]
		if cursor := q.Get("cursor"); cursor != "" {
			raw, e := base64.RawURLEncoding.DecodeString(cursor)
			c := Obj{}
			if e != nil || len(raw) > 400 || json.Unmarshal(raw, &c) != nil || str(c["id"]) == "" || num(c["created"]) < 0 {
				fail(400, "Invalid page cursor")
			}
			query.args = append(query.args, int64(num(c["created"])), str(c["id"]))
			n := len(query.args)
			query.where += fmt.Sprintf(" AND (created<$%d OR (created=$%d AND id<$%d))", n-1, n-1, n)
		}
		rows := a.rows("SELECT id,created,data FROM events WHERE "+query.where+" ORDER BY created DESC,id DESC LIMIT "+strconv.Itoa(limit+1), query.args...)
		hasMore := len(rows) > limit
		if hasMore {
			rows = rows[:limit]
		}
		items := []Obj{}
		next := ""
		for _, row := range rows {
			m := Obj{}
			json.Unmarshal([]byte(str(row["data"])), &m)
			m["created"] = row["created"]
			m["id"] = row["id"]
			items = append(items, m)
		}
		if hasMore && len(rows) > 0 {
			last := rows[len(rows)-1]
			next = base64.RawURLEncoding.EncodeToString([]byte(jsonstr(Obj{"created": last["created"], "id": last["id"]})))
		}
		return Obj{"data": Obj{"items": items, "total": total, "next_cursor": next, "has_more": hasMore, "from": query.from, "to": query.to, "limit": limit}}
	}
	// Aggregate in PostgreSQL across the entire selected window, never a UI page.
	base := " FROM events WHERE " + query.where
	aggregate := a.first(`SELECT count(*) AS requests,
 count(*) FILTER(WHERE (data::jsonb->>'status')::int BETWEEN 200 AND 399) AS successes,
 count(*) FILTER(WHERE (data::jsonb->>'status')::int>=400) AS failed_requests,
 count(*) FILTER(WHERE (data::jsonb->>'status')::int>=500) AS errors,
 count(*) FILTER(WHERE (data::jsonb->>'status')::int=403) AS blocked,
 count(*) FILTER(WHERE data::jsonb->>'cache'='hit') AS cache_hits,
 COALESCE(sum((data::jsonb->>'tokens')::bigint) FILTER(WHERE data::jsonb->>'cache'='hit'),0) AS cache_replay_tokens,
 count(*) FILTER(WHERE data::jsonb->>'synthetic'='true') AS synthetic_requests,
 count(*) FILTER(WHERE NOT COALESCE((data::jsonb->>'usage_known')::boolean,false)) AS unknown_usage_requests,
 count(*) FILTER(WHERE data::jsonb->>'estimated_cost_usd' IS NULL) AS unpriced_requests,
 COALESCE(sum((data::jsonb->>'input_tokens')::bigint),0) AS input_tokens,
 COALESCE(sum((data::jsonb->>'output_tokens')::bigint),0) AS output_tokens,
 COALESCE(sum((data::jsonb->>'tokens')::bigint),0) AS tokens,
 COALESCE(sum((data::jsonb->>'estimated_cost_usd')::numeric),0)::double precision AS estimated_cost_usd,
 COALESCE(percentile_cont(0.5) WITHIN GROUP(ORDER BY (data::jsonb->>'duration_ms')::double precision),0) AS p50_ms,
 COALESCE(percentile_cont(0.95) WITHIN GROUP(ORDER BY (data::jsonb->>'duration_ms')::double precision),0) AS p95_ms,
 COALESCE(percentile_cont(0.99) WITHIN GROUP(ORDER BY (data::jsonb->>'duration_ms')::double precision),0) AS p99_ms`+base, query.args...)
	step := int64(300)
	if query.to-query.from > 6*3600 {
		step = 3600
	}
	if query.to-query.from > 7*86400 {
		step = 86400
	}
	aggregate["series"] = a.rows(`SELECT (created/`+strconv.FormatInt(step, 10)+`)*`+strconv.FormatInt(step, 10)+` AS bucket,count(*) AS requests,count(*) FILTER(WHERE (data::jsonb->>'status')::int>=400) AS failures,COALESCE(sum((data::jsonb->>'tokens')::bigint),0) AS tokens`+base+` GROUP BY bucket ORDER BY bucket`, query.args...)
	aggregate["models"] = a.rows(`SELECT COALESCE(data::jsonb->>'model','Unresolved') AS model,COALESCE(data::jsonb->>'provider','—') AS provider,count(*) AS requests,count(*) FILTER(WHERE data::jsonb->>'estimated_cost_usd' IS NULL) AS unpriced_requests,count(*) FILTER(WHERE (data::jsonb->>'status')::int>=400) AS failures,COALESCE(sum((data::jsonb->>'input_tokens')::bigint),0) AS input_tokens,COALESCE(sum((data::jsonb->>'output_tokens')::bigint),0) AS output_tokens,COALESCE(sum((data::jsonb->>'estimated_cost_usd')::numeric),0)::double precision AS cost,COALESCE(percentile_cont(0.95) WITHIN GROUP(ORDER BY (data::jsonb->>'duration_ms')::double precision),0) AS p95_ms`+base+` GROUP BY model,provider ORDER BY requests DESC LIMIT 100`, query.args...)
	aggregate["from"] = query.from
	aggregate["to"] = query.to
	aggregate["bucket_seconds"] = step
	aggregate["window"] = "All matching persisted requests in selected time window"
	aggregate["generated_at"] = time.Now().UTC().Format(time.RFC3339)
	aggregate["pricing_note"] = "Configured estimates; unpriced requests are excluded from estimated spend, not treated as free"
	return Obj{"data": aggregate}
}
