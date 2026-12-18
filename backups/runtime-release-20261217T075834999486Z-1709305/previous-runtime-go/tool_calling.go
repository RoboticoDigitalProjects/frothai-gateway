package main

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
)

var toolFunctionName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func toolContext(b Obj) bool {
	if b["tools"] != nil || b["tool_choice"] != nil || b["functions"] != nil || b["function_call"] != nil {
		return true
	}
	for _, v := range arr(b["messages"]) {
		m := obj(v)
		if str(m["role"]) == "tool" || m["tool_calls"] != nil {
			return true
		}
	}
	return false
}
func toolAdapter(adapter string) bool { return adapter == "openai" || adapter == "gemini" }
func checkToolAdapter(provider, b Obj) {
	if toolContext(b) && !toolAdapter(str(provider["adapter"])) {
		fail(400, "Function tools require an OpenAI-compatible connection. For Ollama use its /v1 endpoint with the OpenAI adapter; native Anthropic/Ollama tool translation is not supported.")
	}
}
func validateTools(b Obj) map[string]bool {
	if b["functions"] != nil || b["function_call"] != nil {
		fail(400, "Use tools and tool_choice; legacy functions/function_call are not supported")
	}
	names := map[string]bool{}
	if raw := b["tools"]; raw != nil {
		tools, ok := raw.([]any)
		if !ok || len(tools) > 128 {
			fail(400, "tools must be an array of at most 128 function definitions")
		}
		for _, v := range tools {
			t, ok := v.(map[string]any)
			if !ok || str(t["type"]) != "function" {
				fail(400, "Only function tools are supported")
			}
			f, ok := t["function"].(map[string]any)
			if !ok || !toolFunctionName.MatchString(str(f["name"])) || names[str(f["name"])] {
				fail(400, "Tool functions require unique valid names of 1–64 characters")
			}
			names[str(f["name"])] = true
			if d := f["description"]; d != nil {
				if s, ok := d.(string); !ok || len(s) > 16384 {
					fail(400, "Tool description must be text of at most 16384 bytes")
				}
			}
			if p := f["parameters"]; p != nil {
				if _, ok := p.(map[string]any); !ok {
					fail(400, "Function parameters must be a JSON Schema object")
				}
			}
			if v := f["strict"]; v != nil {
				if _, ok := v.(bool); !ok {
					fail(400, "Function strict must be boolean")
				}
			}
		}
	}
	if v := b["parallel_tool_calls"]; v != nil {
		if _, ok := v.(bool); !ok {
			fail(400, "parallel_tool_calls must be boolean")
		}
	}
	if c := b["tool_choice"]; c != nil {
		switch v := c.(type) {
		case string:
			if v != "auto" && v != "none" && v != "required" {
				fail(400, "tool_choice must be auto, none, required or a named function")
			}
			if v == "required" && len(names) == 0 {
				fail(400, "tool_choice required needs at least one tool")
			}
		case map[string]any:
			if str(v["type"]) != "function" || !names[str(obj(v["function"])["name"])] {
				fail(400, "Named tool_choice must refer to a declared function")
			}
		default:
			fail(400, "Invalid tool_choice")
		}
	}
	return names
}
func validateToolCalls(raw any, status int) []any {
	calls, ok := raw.([]any)
	if !ok || len(calls) > 128 {
		fail(status, "tool_calls must be an array of at most 128 function calls")
	}
	seen := map[string]bool{}
	for _, v := range calls {
		c, ok := v.(map[string]any)
		if !ok {
			fail(status, "Invalid tool call")
		}
		id := str(c["id"])
		if id == "" || len(id) > 256 || strings.IndexFunc(id, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 || seen[id] {
			fail(status, "Tool call IDs must be non-empty and unique")
		}
		seen[id] = true
		f, ok := c["function"].(map[string]any)
		if !ok || str(c["type"]) != "function" || !toolFunctionName.MatchString(str(f["name"])) {
			fail(status, "Invalid function tool call")
		}
		if arguments, ok := f["arguments"].(string); !ok || len(arguments) > 1024*1024 {
			fail(status, "Tool function arguments must be a string of at most 1 MiB")
		}
	}
	return calls
}
func validateChatMessages(raw any) []any {
	messages, ok := raw.([]any)
	if !ok || len(messages) == 0 || len(messages) > 100 {
		fail(400, "messages must contain 1–100 messages")
	}
	pending := map[string]bool{}
	for _, v := range messages {
		m, ok := v.(map[string]any)
		if !ok {
			fail(400, "Each message must be an object")
		}
		role := str(m["role"])
		_, text := m["content"].(string)
		if role != "tool" && len(pending) > 0 {
			fail(400, "Supply all pending tool results before the next conversation message")
		}
		switch role {
		case "system", "user":
			if !text || m["tool_calls"] != nil || m["tool_call_id"] != nil {
				fail(400, "System/user messages require text content and cannot contain tool calls")
			}
		case "assistant":
			if m["tool_call_id"] != nil {
				fail(400, "Only tool messages may contain tool_call_id")
			}
			if m["tool_calls"] != nil {
				for _, v := range validateToolCalls(m["tool_calls"], 400) {
					id := str(obj(v)["id"])
					pending[id] = true
				}
				if (m["content"] != nil || len(arr(m["tool_calls"])) == 0) && !text {
					fail(400, "Assistant tool-call content must be text or null")
				}
			} else if !text {
				fail(400, "Assistant messages require text or function tool calls")
			}
		case "tool":
			id := str(m["tool_call_id"])
			if !text || !pending[id] || m["tool_calls"] != nil {
				fail(400, "Tool results require text content and a matching pending tool_call_id")
			}
			delete(pending, id)
		default:
			fail(400, "Supported roles are system, user, assistant and tool with text content")
		}
	}
	if len(pending) > 0 {
		fail(400, "Execute pending tools in your application and include their results before requesting another completion")
	}
	return arr(clone(Obj{"messages": messages})["messages"])
}

// Redaction must not turn structured tool arguments into invalid JSON or rename
// protocol/schema keys. Malformed model JSON may pass unchanged for application
// validation; a requested redaction of malformed/structurally changed JSON blocks.
func sameJSONShape(a, b any) bool {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			next, ok := y[k]
			if !ok || !sameJSONShape(v, next) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i, v := range x {
			if !sameJSONShape(v, y[i]) {
				return false
			}
		}
		return true
	case string:
		_, ok := b.(string)
		return ok
	case float64:
		_, ok := b.(float64)
		return ok
	case bool:
		_, ok := b.(bool)
		return ok
	default:
		return a == nil && b == nil
	}
}
func (a *App) toolArgumentChecks(ws, stage, raw string, ids []string, trail *[]Obj) (string, bool) {
	filtered, denied := a.checks(ws, stage, raw, ids, trail)
	if denied || filtered == raw {
		return filtered, denied
	}
	var before, after any
	if json.Unmarshal([]byte(raw), &before) != nil || json.Unmarshal([]byte(filtered), &after) != nil || !sameJSONShape(before, after) {
		*trail = append(*trail, Obj{"stage": stage, "check": "tool argument structure", "outcome": "blocked"})
		return raw, true
	}
	return filtered, false
}
func (a *App) filterToolInputs(ws string, b Obj, messages []any, ids []string, trail *[]Obj) bool {
	denied := false
	// Definitions are a protocol contract: scan them but never silently rewrite it.
	if b["tools"] != nil {
		raw := jsonstr(b["tools"])
		filtered, blocked := a.checks(ws, "input", raw, ids, trail)
		if blocked || filtered != raw {
			denied = true
			*trail = append(*trail, Obj{"stage": "input", "check": "tool definition contract", "outcome": "blocked"})
		}
	}
	for _, v := range messages {
		m := obj(v)
		if text, ok := m["content"].(string); ok {
			filtered, blocked := a.checks(ws, "input", text, ids, trail)
			m["content"] = filtered
			denied = denied || blocked
		}
		for _, v := range arr(m["tool_calls"]) {
			f := obj(obj(v)["function"])
			filtered, blocked := a.toolArgumentChecks(ws, "input", str(f["arguments"]), ids, trail)
			f["arguments"] = filtered
			denied = denied || blocked
		}
	}
	return denied
}
func (a *App) filterChatOutput(ws string, out, b Obj, ids []string, trail *[]Obj) bool {
	choices := arr(out["choices"])
	if len(choices) == 0 {
		fail(502, "Provider response has no completion choices")
	}
	allowed := map[string]bool{}
	for _, v := range arr(b["tools"]) {
		allowed[str(obj(obj(v)["function"])["name"])] = true
	}
	denied := false
	for _, v := range choices {
		choice := obj(v)
		message := obj(choice["message"])
		text, isText := message["content"].(string)
		calls := []any{}
		if message["tool_calls"] != nil {
			calls = validateToolCalls(message["tool_calls"], 502)
		}
		if !isText && (message["content"] != nil || len(calls) == 0) {
			fail(502, "Provider response needs text content or function tool calls")
		}
		if isText {
			filtered, blocked := a.checks(ws, "output", text, ids, trail)
			message["content"] = filtered
			denied = denied || blocked
		}
		if len(calls) > 0 && str(choice["finish_reason"]) == "" {
			choice["finish_reason"] = "tool_calls"
		}
		if str(choice["finish_reason"]) == "tool_calls" && len(calls) == 0 {
			fail(502, "Provider omitted tool_calls for its tool_calls finish reason")
		}
		if b["parallel_tool_calls"] == false && len(calls) > 1 {
			fail(502, "Provider returned parallel calls when parallel_tool_calls is false")
		}
		forced := str(obj(obj(b["tool_choice"])["function"])["name"])
		choiceMode, _ := b["tool_choice"].(string)
		if (choiceMode == "required" || forced != "") && len(calls) == 0 {
			fail(502, "Provider did not honor required tool_choice")
		}
		if choiceMode == "none" && len(calls) > 0 {
			fail(502, "Provider returned tool calls when tool_choice is none")
		}
		for _, v := range calls {
			f := obj(obj(v)["function"])
			name := str(f["name"])
			if !allowed[name] || forced != "" && forced != name {
				fail(502, "Provider returned an undeclared or unselected function")
			}
			filtered, blocked := a.toolArgumentChecks(ws, "output", str(f["arguments"]), ids, trail)
			f["arguments"] = filtered
			denied = denied || blocked
		}
	}
	return denied
}

// Upstream is buffered and validated before any SSE bytes are sent. Each tool
// argument string is one valid delta; clients assemble it using tool index.
func chatStreamChunks(payload Obj) []Obj {
	chunks := []Obj{}
	id := fallback(payload["id"], uid("chat_"))
	created := payload["created"]
	if created == nil {
		created = seconds()
	}
	lastChoices := []any{}
	for _, v := range arr(payload["choices"]) {
		c := obj(v)
		index := num(c["index"])
		m := obj(c["message"])
		emit := func(delta Obj) {
			chunks = append(chunks, Obj{"id": id, "created": created, "object": "chat.completion.chunk", "model": payload["model"], "choices": []any{Obj{"index": index, "delta": delta, "finish_reason": nil}}})
		}
		emit(Obj{"role": "assistant"})
		text := []rune(str(m["content"]))
		for i := 0; i < len(text); i += 32 {
			end := i + 32
			if end > len(text) {
				end = len(text)
			}
			emit(Obj{"content": string(text[i:end])})
		}
		for j, v := range arr(m["tool_calls"]) {
			call := clone(obj(v))
			call["index"] = j
			emit(Obj{"tool_calls": []any{call}})
		}
		lastChoices = append(lastChoices, Obj{"index": index, "delta": Obj{}, "finish_reason": fallback(c["finish_reason"], "stop")})
	}
	chunks = append(chunks, Obj{"id": id, "created": created, "object": "chat.completion.chunk", "model": payload["model"], "choices": lastChoices, "usage": payload["usage"], "frothai": payload["frothai"]})
	return chunks
}
