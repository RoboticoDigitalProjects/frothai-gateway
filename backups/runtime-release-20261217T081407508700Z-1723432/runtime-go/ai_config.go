package main

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"regexp"
	"time"
)

var generationKeys = map[string]bool{"temperature": true, "max_tokens": true, "top_p": true, "presence_penalty": true, "frequency_penalty": true, "seed": true, "max_completion_tokens": true, "n": true}

func validateGeneration(v any) Obj {
	if v == nil {
		return Obj{}
	}
	m, ok := v.(map[string]any)
	if !ok {
		fail(400, "Generation defaults must be a JSON object")
	}
	for k, v := range m {
		n, ok := v.(float64)
		if !generationKeys[k] || !ok {
			fail(400, "Unsupported or non-numeric generation default: "+k)
		}
		switch k {
		case "temperature":
			if n < 0 || n > 2 {
				fail(400, "Temperature must be 0–2")
			}
		case "top_p":
			if n < 0 || n > 1 {
				fail(400, "top_p must be 0–1")
			}
		case "n":
			if n != 1 {
				fail(400, "Only one completion per request is supported")
			}
		case "max_tokens", "max_completion_tokens":
			if n < 1 || n > 131072 || n != float64(int(n)) {
				fail(400, "max_tokens must be an integer from 1–131072")
			}
		case "presence_penalty", "frequency_penalty":
			if n < -2 || n > 2 {
				fail(400, "Penalties must be -2–2")
			}
		case "seed":
			if n != float64(int(n)) {
				fail(400, "seed must be an integer")
			}
		}
	}
	return m
}
func applyGeneration(request, config Obj) Obj {
	out := clone(request)
	for k, v := range obj(config["generation_defaults"]) {
		if _, exists := out[k]; !exists {
			out[k] = v
		}
	}
	for k, v := range obj(config["generation_overrides"]) {
		out[k] = v
	}
	return out
}
func validateAIConfig(d Obj) {
	d["generation_defaults"] = validateGeneration(d["generation_defaults"])
	d["generation_overrides"] = validateGeneration(d["generation_overrides"])
	mode := str(d["strategy"])
	if mode == "" {
		mode = "single"
		d["strategy"] = mode
	}
	if mode != "single" && mode != "loadbalance" {
		fail(400, "Invalid routing strategy")
	}
	if mode == "loadbalance" {
		targets, ok := d["targets"].([]any)
		if !ok || len(targets) < 2 || len(targets) > 10 {
			fail(400, "Load balancing requires 2–10 targets")
		}
		sum := 0.0
		seen := map[string]bool{}
		for _, v := range targets {
			t := obj(v)
			id := str(t["provider_id"])
			w, ok := t["weight"].(float64)
			if id == "" || seen[id] || !ok || w < 0 || w > 100 {
				fail(400, "Targets require unique provider IDs and weights from 0–100")
			}
			seen[id] = true
			sum += w
		}
		if sum <= 0 {
			fail(400, "At least one routing weight must be positive")
		}
	}

	for _, spec := range []struct {
		k             string
		def, min, max int
	}{{"retry_attempts", 0, 0, 3}, {"attempt_timeout_ms", 60000, 100, 60000}} {
		if d[spec.k] == nil {
			d[spec.k] = spec.def
		}
		n := num(d[spec.k])
		if n < spec.min || n > spec.max {
			fail(400, "Invalid "+spec.k)
		}
		switch v := d[spec.k].(type) {
		case float64:
			if v != float64(n) {
				fail(400, spec.k+" must be an integer")
			}
		}
	}
}
func extendedGuard(g Obj, text string) (bool, bool) {
	switch str(g["plugin"]) {
	case "regex":
		r, e := regexp.Compile(str(g["pattern"]))
		if e != nil {
			fail(400, "Invalid guardrail regular expression")
		}
		return r.MatchString(text), true
	case "json":
		return !json.Valid([]byte(text)), true
	}
	return false, false
}
func validateExtendedGuard(d Obj) {
	if str(d["plugin"]) == "regex" {
		p := required(d["pattern"], "Regex pattern", 2000)
		if _, e := regexp.Compile(p); e != nil {
			fail(400, "Invalid regular expression")
		}
	}
	if str(d["plugin"]) == "json" && (str(d["stage"]) != "output" || str(d["action"]) == "redact") {
		fail(400, "JSON validation requires output stage and block or observe action")
	}
}

// Each attempt is bounded by both the config timeout and the outer request deadline.
func (a *App) configuredCall(ctx context.Context, ws string, provider, request, config Obj, operation string, trail *[]Obj) (Obj, error) {
	checkToolAdapter(provider, request)
	attempts := num(config["retry_attempts"])
	timeout := num(config["attempt_timeout_ms"])
	if timeout == 0 {
		timeout = 60000
	}
	var out Obj
	var err error
	for i := 0; i <= attempts; i++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if i > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(100*(1<<(i-1))) * time.Millisecond):
			}
		}
		started := time.Now()
		attempt, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Millisecond)
		out, err = a.callProvider(attempt, ws, provider, request, operation)
		cancel()
		*trail = append(*trail, Obj{"stage": "attempt", "provider": provider["name"], "attempt": i + 1, "duration_ms": float64(time.Since(started).Microseconds()) / 1000, "outcome": map[bool]string{true: "error", false: "completed"}[err != nil]})
		if err == nil || !safeFallback(err) || ctx.Err() != nil {
			break
		}
	}
	return out, err
}

func selectAITarget(p Obj) string {
	if str(p["strategy"]) != "loadbalance" {
		return str(p["provider_id"])
	}
	total := 0.0
	for _, v := range arr(p["targets"]) {
		total += floatNum(obj(v)["weight"])
	}
	pick := rand.Float64() * total
	for _, v := range arr(p["targets"]) {
		t := obj(v)
		pick -= floatNum(t["weight"])
		if pick < 0 {
			return str(t["provider_id"])
		}
	}
	return str(p["provider_id"])
}
func floatNum(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	}
	return 0
}
