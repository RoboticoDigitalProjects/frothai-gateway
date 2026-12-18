package main

import (
	"math"
	"testing"
)

func TestCostEstimate(t *testing.T) {
	p := Obj{"pricing_enabled": true, "input_usd_per_million": 2.5, "output_usd_per_million": 10.0}
	usage := Obj{"prompt_tokens": 1000, "completion_tokens": 200}
	got := costEstimate(p, usage, "miss", true)
	if math.Abs(got["estimated_cost_usd"].(float64)-.0045) > 1e-12 || got["cost_status"] != "estimated" {
		t.Fatal(got)
	}
	snapshot := obj(got["pricing_snapshot"])
	p["input_usd_per_million"] = 99.0
	if snapshot["input_usd_per_million"] != 2.5 {
		t.Fatal("historical rate mutated")
	}
	for _, tc := range []struct {
		name      string
		p, usage  Obj
		cache     string
		attempted bool
		status    string
		known     bool
	}{
		{"unpriced", Obj{}, usage, "miss", true, "not_configured", false},
		{"unknown usage", p, Obj{}, "miss", true, "usage_unavailable", false},
		{"partial usage", p, Obj{"prompt_tokens": 100}, "miss", true, "usage_unavailable", false},
		{"cache replay", p, usage, "hit", false, "no_upstream_charge", true},
		{"blocked before provider", p, Obj{}, "miss", false, "no_upstream_charge", true},
		{"synthetic", Obj{"synthetic": true}, usage, "miss", true, "no_upstream_charge", true},
		{"explicit free rates", Obj{"pricing_enabled": true, "input_usd_per_million": 0, "output_usd_per_million": 0}, usage, "miss", true, "estimated", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := costEstimate(tc.p, tc.usage, tc.cache, tc.attempted)
			if e["cost_status"] != tc.status || (e["estimated_cost_usd"] != nil) != tc.known {
				t.Fatal(e)
			}
		})
	}
}
