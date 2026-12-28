package main

import (
	"encoding/json"
	"net/http"
	"strings"
)

func jsonTaskSave(r *http.Request) bool {
	if r.Method != http.MethodPost || !strings.EqualFold(strings.TrimSpace(r.Header.Get("Accept")), "application/json") {
		return false
	}
	return strings.HasSuffix(r.Pattern, "/tasks") || strings.HasSuffix(r.Pattern, "/tasks/{id}/edit")
}
func sendTaskJSON(w http.ResponseWriter, status int, payload map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Add("Vary", "Accept")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
