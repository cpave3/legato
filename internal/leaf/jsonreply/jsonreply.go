// Package jsonreply writes an HTTP answer as JSON: the native bridges' every
// answer. It imports only the standard library (ADR 1).
package jsonreply

import (
	"encoding/json"
	"net/http"
)

// Write answers with status and value as JSON. An encoding error is not
// reported: the status line has gone out by then.
func Write(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
