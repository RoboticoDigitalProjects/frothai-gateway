package main

import (
	_ "embed"
	"encoding/json"
)

//go:embed openapi.json
var controlPlaneOpenAPI []byte

func openAPIDocument() Obj {
	out := Obj{}
	if json.Unmarshal(controlPlaneOpenAPI, &out) != nil {
		fail(500, "Invalid REST API document")
	}
	return out
}
