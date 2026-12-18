package main

import "testing"

func TestConfigDefaultsPreserveCaller(t *testing.T) {
	c := Obj{"generation_defaults": Obj{"max_tokens": float64(100), "temperature": .3}}
	req := Obj{"temperature": .8}
	out := applyGeneration(req, c)
	if out["temperature"] != .8 || out["max_tokens"] != float64(100) {
		t.Fatal(out)
	}
	if req["max_tokens"] != nil {
		t.Fatal("mutated caller")
	}
}
func TestExtendedGuardSemantics(t *testing.T) {
	for _, v := range []struct {
		rule, text string
		want       bool
	}{{"regex", "id=123", true}, {"regex", "safe", false}, {"json", `{"ok":true}`, false}, {"json", `{broken`, true}} {
		match, known := extendedGuard(Obj{"plugin": v.rule, "pattern": `\d{3}`}, v.text)
		if !known || match != v.want {
			t.Fatal(v)
		}
	}
}
func TestInvalidGenerationAndGuards(t *testing.T) {
	for _, fn := range []func(){func() { validateGeneration(Obj{"model": "other"}) }, func() { validateGeneration(Obj{"temperature": 3.0}) }, func() { validateGeneration(Obj{"max_tokens": 2.5}) }, func() { validateExtendedGuard(Obj{"plugin": "regex", "pattern": "["}) }, func() { validateExtendedGuard(Obj{"plugin": "json", "stage": "input", "action": "block"}) }, func() { validateAIConfig(Obj{"retry_attempts": 4.0}) }} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("invalid setting accepted")
				}
			}()
			fn()
		}()
	}
}
func TestWeightedSelectionSkipsZero(t *testing.T) {
	p := Obj{"strategy": "loadbalance", "targets": []any{Obj{"provider_id": "paused", "weight": 0.0}, Obj{"provider_id": "live", "weight": 100.0}}}
	for i := 0; i < 100; i++ {
		if selectAITarget(p) != "live" {
			t.Fatal("selected paused target")
		}
	}
}
