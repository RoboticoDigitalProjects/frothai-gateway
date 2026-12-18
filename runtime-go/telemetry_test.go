package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTelemetryWindowAndFilterValidation(t *testing.T) {
	a := &App{}
	who := Obj{"role": "owner"}
	for _, query := range []string{"from=-1", "from=0", "status=oops", "min_ms=NaN", "min_ms=+Inf", "service_type=secret", "type=unknown"} {
		r := httptest.NewRequest("GET", "https://localhost/api/analytics?"+query, nil)
		t.Run(query, func(t *testing.T) { mustFault(t, 400, func() { a.telemetryQuery(r, "main", who) }) })
	}
	r := httptest.NewRequest("GET", "https://localhost/api/events?type=request&status=errors&q=%27%20OR%201%3D1", nil)
	q := a.telemetryQuery(r, "main", who)
	if strings.Contains(q.where, "OR 1=1") {
		t.Fatal("Search was interpolated into SQL")
	}
	if !strings.Contains(q.where, "created >=") || !strings.Contains(q.where, "status") {
		t.Fatal("Server window/status filters missing")
	}
}
