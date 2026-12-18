package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

func (a *App) brokerExtensionRequest(ctx context.Context, ws string, service Obj, request *http.Request) {
	body := Obj{"workspace": ws, "service_id": service["id"], "refs": service["extension_refs"], "method": request.Method, "path": request.URL.Path, "headers": request.Header}
	call, e := http.NewRequestWithContext(ctx, "POST", a.worker.cp+"/internal/extensions", strings.NewReader(jsonstr(body)))
	if e != nil {
		panic(e)
	}
	call.Header.Set("Content-Type", "application/json")
	call.Header.Set("X-Node-ID", a.worker.node)
	call.Header.Set("X-Node-Token", a.worker.token)
	response, e := a.client.Do(call)
	if e != nil {
		fail(503, "Control-plane extension broker unavailable; request was not forwarded")
	}
	defer response.Body.Close()
	out := Obj{}
	if json.NewDecoder(io.LimitReader(response.Body, 65536)).Decode(&out) != nil {
		fail(503, "Invalid extension broker response")
	}
	if response.StatusCode != 200 {
		fail(response.StatusCode, str(obj(out["error"])["message"]))
	}
	for k, v := range obj(out["headers"]) {
		values := []string{}
		for _, value := range arr(v) {
			values = append(values, str(value))
		}
		request.Header[k] = values
	}
}
func (a *App) extensionBroker(r *http.Request, b Obj) Obj {
	id := r.Header.Get("X-Node-ID")
	token := a.workerToken(id)
	if token == "" || !secureNodeToken(token, r.Header.Get("X-Node-Token")) {
		fail(403, "Worker authentication required")
	}
	if n := a.first("SELECT enabled FROM nodes WHERE id=$1", id); n["enabled"] != nil && !flag(n["enabled"]) {
		fail(403, "Worker disabled")
	}
	ws := str(b["workspace"])
	if singleCompany() && ws != a.companyScope() {
		fail(403, "Company mismatch")
	}
	service := a.record(ws, "services", str(b["service_id"]))
	if service["id"] == nil || jsonstr(service["extension_refs"]) != jsonstr(b["refs"]) {
		fail(503, "Extension configuration changed; wait for worker sync")
	}
	request, _ := http.NewRequestWithContext(r.Context(), str(b["method"]), "http://request.invalid"+str(b["path"]), nil)
	if request == nil {
		fail(400, "Invalid extension request")
	}
	for k, v := range obj(b["headers"]) {
		for _, value := range arr(v) {
			request.Header.Add(k, str(value))
		}
	}
	a.serviceDomain = "api"
	a.runAPIExtensions(r.Context(), ws, service, request)
	return Obj{"data": Obj{"headers": request.Header}}
}

func secureNodeToken(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
