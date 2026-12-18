package main

import "testing"

func TestPromptMessagesPreserveRolesAndInput(t *testing.T) {
	p := Obj{"messages": []any{Obj{"role": "system", "content": "Hello {{team}}"}, Obj{"role": "user", "content": "source question"}}}
	out := renderPromptMessages(p, Obj{"team": "QA"})
	if str(obj(out[0])["content"]) != "Hello QA" || str(obj(out[1])["role"]) != "user" {
		t.Fatal(out)
	}
	if str(obj(arr(p["messages"])[0])["content"]) != "Hello {{team}}" {
		t.Fatal("mutated source")
	}
}
func TestGenerationOverridePrecedence(t *testing.T) {
	o := applyGeneration(Obj{"temperature": .9}, Obj{"generation_defaults": Obj{"temperature": .1, "n": 1.0}, "generation_overrides": Obj{"temperature": .2}})
	if o["temperature"] != .2 || o["n"] != 1.0 {
		t.Fatal(o)
	}
}
func TestMigrationCannotEnableMissingCredentialOrBehavior(t *testing.T) {
	a := &App{}
	for _, old := range []Obj{{"migration_requires_credential": true}, {"migration_blockers": []any{"Semantic cache unsupported"}}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("blocked migration activated")
				}
			}()
			a.checkMigrationActivation("", Obj{"enabled": true}, old, Obj{}, "providers")
		}()
	}
}
func TestMessageValidationRejectsUnsupportedRoles(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("unsupported tool template accepted")
		}
	}()
	validatePromptMessages([]any{Obj{"role": "tool", "content": "x"}})
}
