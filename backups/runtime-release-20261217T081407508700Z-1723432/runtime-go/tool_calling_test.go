package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func toolTestRequest() Obj {
	return Obj{"model": "ilmu-v3.1", "messages": []any{Obj{"role": "user", "content": "compare prepaid vs postpaid"}}, "tools": []any{Obj{"type": "function", "function": Obj{"name": "detect_intent", "description": "Classify the user query intent", "parameters": Obj{"type": "object", "properties": Obj{"intent": Obj{"type": "string", "enum": []any{"comparison", "general"}}, "entities": Obj{"type": "array", "items": Obj{"type": "string"}}}, "required": []any{"intent", "entities"}}}}}, "tool_choice": Obj{"type": "function", "function": Obj{"name": "detect_intent"}}}
}
func toolTestCall(id, args string) Obj {
	return Obj{"id": id, "type": "function", "function": Obj{"name": "detect_intent", "arguments": args}}
}
func toolTestResponse(args string) Obj {
	return Obj{"id": "chat_tools", "model": "ilmu-v3.1", "object": "chat.completion", "choices": []any{Obj{"index": 0, "message": Obj{"role": "assistant", "content": nil, "tool_calls": []any{toolTestCall("call_intent", args)}}, "finish_reason": "tool_calls"}}, "usage": Obj{"prompt_tokens": 20, "completion_tokens": 10, "total_tokens": 30}}
}
func toolTestApp(t *testing.T, handler http.HandlerFunc) *App {
	t.Helper()
	t.Setenv("LICENSE_REQUIRED", "false")
	t.Setenv("AI_ONLY_MODE", "true")
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	a := compatApp()
	bundle := a.snapshot
	bundle.Expires = seconds() + 300
	// Use the compatibility fixture's config/source mapping and existing key scope.
	for _, r := range bundle.Resources {
		if r["kind"] == "pipelines" {
			p := obj(r["data"])
			p["alias"] = "tool-test"
			p["prompt_id"] = ""
			p["cache_enabled"] = true
			p["cache_ttl"] = 60
			p["guardrail_ids"] = []any{}
			p["rpm"] = 1000
			p["migration_source"] = Obj{"system": "portkey", "source_id": "pc-crm-co-951e30"}
		}
	}
	bundle.Resources = append(bundle.Resources, Obj{"workspace": "w", "kind": "providers", "data": Obj{"id": "service", "enabled": true, "adapter": "openai", "base_url": server.URL + "/v1", "model": "ilmu-v3.1"}})
	a.worker = reviewWorker(t)
	a.worker.bundle = bundle
	a.role = "data-plane"
	a.node = "runtime-a"
	a.client = server.Client()
	return a
}
func toolHTTP(a *App, b Obj, legacy bool) *httptest.ResponseRecorder {
	request := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(jsonstr(b)))
	request.Header.Set("Content-Type", "application/json")
	if legacy {
		request.Header.Set("X-Portkey-Api-Key", "legacy-test-application-key")
		request.Header.Set("X-Portkey-Config-Id", "pc-crm-co-951e30")
	} else {
		request.Header.Set("Authorization", "Bearer legacy-test-application-key")
		request.Header.Set("X-Portkey-Config", "pc-crm-co-951e30")
	}
	recorder := httptest.NewRecorder()
	a.ServeHTTP(recorder, request)
	return recorder
}
func TestToolCallingUserPayloadAndCompleteLoop(t *testing.T) {
	calls := 0
	a := toolTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		b := Obj{}
		json.NewDecoder(r.Body).Decode(&b)
		if b["model"] != "ilmu-v3.1" || b["stream"] != false || b["pipeline"] != nil {
			t.Error("provider routing contract")
		}
		if calls == 1 {
			if str(obj(obj(b["tool_choice"])["function"])["name"]) != "detect_intent" || len(arr(b["tools"])) != 1 {
				t.Error("tools/choice lost")
			}
			json.NewEncoder(w).Encode(toolTestResponse(`{"intent":"comparison","entities":["prepaid","postpaid"]}`))
		} else {
			ms := arr(b["messages"])
			if len(ms) != 3 || obj(ms[1])["content"] != nil || str(obj(ms[2])["tool_call_id"]) != "call_intent" || str(obj(ms[2])["role"]) != "tool" {
				t.Error("tool continuation altered")
			}
			json.NewEncoder(w).Encode(Obj{"choices": []any{Obj{"index": 0, "message": Obj{"role": "assistant", "content": "Prepaid is paid before use; postpaid afterward.", "tool_calls": []any{}}, "finish_reason": "stop"}}, "usage": Obj{"prompt_tokens": 35, "completion_tokens": 10}})
		}
	})
	first := toolHTTP(a, toolTestRequest(), true)
	if first.Code != 200 {
		t.Fatalf("first %d %s", first.Code, first.Body.String())
	}
	data := Obj{}
	json.Unmarshal(first.Body.Bytes(), &data)
	message := obj(obj(arr(data["choices"])[0])["message"])
	if message["content"] != nil || len(arr(message["tool_calls"])) != 1 || num(obj(data["usage"])["total_tokens"]) != 30 || str(obj(data["frothai"])["trace_id"]) == "" {
		t.Fatal("tool response or receipt lost")
	}
	second := toolTestRequest()
	second["tool_choice"] = "none"
	second["messages"] = append(arr(second["messages"]), message, Obj{"role": "tool", "tool_call_id": "call_intent", "content": `{"intent":"comparison","entities":["prepaid","postpaid"]}`})
	result := toolHTTP(a, second, false)
	if result.Code != 200 || !strings.Contains(result.Body.String(), "Prepaid is paid") || calls != 2 {
		t.Fatalf("continuation %d %s", result.Code, result.Body.String())
	}
}
func TestToolCallingBufferedSSEPreservesCalls(t *testing.T) {
	a := toolTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		b := Obj{}
		json.NewDecoder(r.Body).Decode(&b)
		if b["stream_options"] != nil {
			t.Error("buffered upstream must not receive stream_options")
		}
		json.NewEncoder(w).Encode(toolTestResponse(`{"intent":"comparison","entities":[]}`))
	})
	request := toolTestRequest()
	request["stream"] = true
	request["stream_options"] = Obj{"include_usage": true}
	result := toolHTTP(a, request, true)
	if result.Code != 200 || !strings.Contains(result.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("SSE failed %d", result.Code)
	}
	found := false
	finish := false
	for _, line := range strings.Split(result.Body.String(), "\n") {
		if !strings.HasPrefix(line, "data: ") || line == "data: [DONE]" {
			continue
		}
		chunk := Obj{}
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &chunk) != nil {
			t.Fatal("bad SSE")
		}
		for _, v := range arr(chunk["choices"]) {
			c := obj(v)
			if c["finish_reason"] == "tool_calls" {
				finish = true
			}
			for _, call := range arr(obj(c["delta"])["tool_calls"]) {
				x := obj(call)
				if num(x["index"]) != 0 || str(x["id"]) != "call_intent" || str(obj(x["function"])["arguments"]) != `{"intent":"comparison","entities":[]}` {
					t.Fatal("tool delta altered")
				}
				found = true
			}
		}
	}
	if !found || !finish || !strings.Contains(result.Body.String(), "data: [DONE]") {
		t.Fatal("missing SSE tool protocol")
	}
}
func TestToolCallingRejectsMalformedRequestsBeforeProvider(t *testing.T) {
	var calls atomic.Int64
	a := toolTestApp(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1) })
	cases := []Obj{}
	b := toolTestRequest()
	b["tool_choice"] = Obj{"type": "function", "function": Obj{"name": "not_declared"}}
	cases = append(cases, b)
	b = toolTestRequest()
	b["parallel_tool_calls"] = "false"
	cases = append(cases, b)
	b = toolTestRequest()
	b["messages"] = []any{Obj{"role": "tool", "tool_call_id": "missing", "content": "result"}}
	cases = append(cases, b)
	b = toolTestRequest()
	b["messages"] = []any{Obj{"role": "assistant", "content": nil, "tool_calls": []any{toolTestCall("same", "{}"), toolTestCall("same", "{}")}}}
	cases = append(cases, b)
	b = toolTestRequest()
	b["messages"] = []any{Obj{"role": "assistant", "tool_calls": []any{toolTestCall("a", "{}")}}, Obj{"role": "user", "content": "next"}}
	cases = append(cases, b)
	b = toolTestRequest()
	obj(arr(b["tools"])[0])["type"] = "custom"
	cases = append(cases, b)
	for i, b := range cases {
		result := toolHTTP(a, b, true)
		if result.Code != 400 {
			t.Fatalf("case %d: %d", i, result.Code)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("malformed request reached provider")
	}
}
func TestToolCallingRejectsMalformedProviderOutput(t *testing.T) {
	for _, mode := range []string{"unselected", "no_calls", "parallel", "bad_args_type"} {
		t.Run(mode, func(t *testing.T) {
			a := toolTestApp(t, func(w http.ResponseWriter, r *http.Request) {
				out := toolTestResponse(`{}`)
				message := obj(obj(arr(out["choices"])[0])["message"])
				switch mode {
				case "unselected":
					obj(obj(arr(message["tool_calls"])[0])["function"])["name"] = "unknown"
				case "no_calls":
					message["tool_calls"] = []any{}
					message["content"] = "ignored choice"
				case "parallel":
					message["tool_calls"] = append(arr(message["tool_calls"]), toolTestCall("other", "{}"))
				case "bad_args_type":
					obj(obj(arr(message["tool_calls"])[0])["function"])["arguments"] = Obj{}
				}
				json.NewEncoder(w).Encode(out)
			})
			b := toolTestRequest()
			b["parallel_tool_calls"] = false
			if got := toolHTTP(a, b, true); got.Code != 502 {
				t.Fatalf("%d %s", got.Code, got.Body.String())
			}
		})
	}
}
func TestToolCallingPoliciesAndCache(t *testing.T) {
	var calls atomic.Int64
	a := toolTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		json.NewEncoder(w).Encode(toolTestResponse(`{"email":"demo@example.test"}`))
	})
	a.snapshot.Resources = append(a.snapshot.Resources, Obj{"workspace": "w", "kind": "guardrails", "data": Obj{"id": "g", "plugin": "email", "stage": "output", "action": "redact", "enabled": true}})
	for _, r := range a.snapshot.Resources {
		if r["kind"] == "pipelines" {
			obj(r["data"])["guardrail_ids"] = []any{"g"}
		}
	}
	for i := 0; i < 2; i++ {
		result := toolHTTP(a, toolTestRequest(), true)
		if result.Code != 200 || strings.Contains(result.Body.String(), "demo@example.test") || !strings.Contains(result.Body.String(), "[REDACTED]") {
			t.Fatalf("policy %d %s", result.Code, result.Body.String())
		}
	}
	if calls.Load() != 2 {
		t.Fatal("tool responses must bypass cache")
	}
	for _, r := range a.snapshot.Resources {
		if r["kind"] == "guardrails" {
			obj(r["data"])["plugin"] = "contains"
			obj(r["data"])["pattern"] = "email"
		}
	}
	result := toolHTTP(a, toolTestRequest(), true)
	if result.Code != 403 {
		t.Fatalf("structural argument redaction must block: %d", result.Code)
	}
}
func TestToolCallingInputHistoryPolicyAndNativeRejection(t *testing.T) {
	a := toolTestApp(t, func(w http.ResponseWriter, r *http.Request) { t.Error("blocked request reached upstream") })
	a.snapshot.Resources = append(a.snapshot.Resources, Obj{"workspace": "w", "kind": "guardrails", "data": Obj{"id": "g", "plugin": "contains", "pattern": "SECRET_", "stage": "input", "action": "block", "enabled": true}})
	for _, r := range a.snapshot.Resources {
		if r["kind"] == "pipelines" {
			obj(r["data"])["guardrail_ids"] = []any{"g"}
		}
	}
	b := toolTestRequest()
	b["messages"] = append(arr(b["messages"]), Obj{"role": "assistant", "content": nil, "tool_calls": []any{toolTestCall("id", `{"value":"SECRET_X"}`)}}, Obj{"role": "tool", "tool_call_id": "id", "content": "result"})
	if got := toolHTTP(a, b, true); got.Code != 403 {
		t.Fatalf("history guard %d", got.Code)
	}
	for _, r := range a.snapshot.Resources {
		if r["kind"] == "providers" {
			obj(r["data"])["adapter"] = "anthropic"
		}
	}
	if got := toolHTTP(a, toolTestRequest(), true); got.Code != 400 {
		t.Fatalf("native unsupported %d", got.Code)
	}
}
func TestToolCallingNamesStrictAndNoArgumentContentMutation(t *testing.T) {
	b := toolTestRequest()
	validateTools(b)
	obj(obj(arr(b["tools"])[0])["function"])["strict"] = true
	validateTools(b)
	messages := []any{Obj{"role": "assistant", "content": nil, "tool_calls": []any{toolTestCall("id", "not valid JSON")}}, Obj{"role": "tool", "tool_call_id": "id", "content": "application handles bad arguments"}}
	validateChatMessages(messages)
	a := &App{}
	trail := []Obj{}
	raw := "not valid JSON"
	out, blocked := a.toolArgumentChecks("ws", "output", raw, nil, &trail)
	if blocked || out != raw {
		t.Fatal("unchanged model JSON must be passed to app for validation")
	}
}

func TestToolCallingParallelChoicesAndTracePrivacy(t *testing.T) {
 a:=toolTestApp(t,func(w http.ResponseWriter,r *http.Request){out:=toolTestResponse(`{"value":"PRIVATE_ARGUMENT_SENTINEL"}`);m:=obj(obj(arr(out["choices"])[0])["message"]);m["tool_calls"]=append(arr(m["tool_calls"]),toolTestCall("second_call",`{"intent":"comparison"}`));json.NewEncoder(w).Encode(out)})
 b:=toolTestRequest();b["parallel_tool_calls"]=true;result:=toolHTTP(a,b,true);if result.Code!=200 {t.Fatalf("parallel %d %s",result.Code,result.Body.String())}
 if strings.Contains(jsonstr(a.worker.queue),"PRIVATE_ARGUMENT_SENTINEL") {t.Fatal("tool arguments leaked to telemetry")}
 if len(a.worker.queue)!=1 || num(a.worker.queue[0].Event["tool_call_count"])!=2 {t.Fatal("tool call count not captured")}
}
func TestToolCallingGuardsAllCompletionChoices(t *testing.T) {
 a:=toolTestApp(t,func(w http.ResponseWriter,r *http.Request){out:=toolTestResponse(`{"secret":"SECRET_DEMO"}`);out["choices"]=append([]any{Obj{"index":0,"message":Obj{"role":"assistant","content":"safe"},"finish_reason":"stop"}},arr(out["choices"])...);obj(arr(out["choices"])[1])["index"]=1;json.NewEncoder(w).Encode(out)})
 a.snapshot.Resources=append(a.snapshot.Resources,Obj{"workspace":"w","kind":"guardrails","data":Obj{"id":"g","plugin":"secret","stage":"output","action":"block","enabled":true}})
 for _,r:=range a.snapshot.Resources {if r["kind"]=="pipelines" {obj(r["data"])["guardrail_ids"]=[]any{"g"}}}
 b:=toolTestRequest();b["tool_choice"]="auto";if got:=toolHTTP(a,b,true);got.Code!=403 {t.Fatalf("second choice guard %d",got.Code)}
}
