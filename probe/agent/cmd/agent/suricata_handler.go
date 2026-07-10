package main

import (
	"encoding/json"
	"net/http"

	"netsentry/probe/agent/internal/suricata"
)

// suricataStatusHandler returns the current Suricata IDS status.
// If mgr is nil (suricata disabled), returns {"enabled":false}.
func suricataStatusHandler(mgr *suricata.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if mgr == nil {
			w.Write([]byte(`{"enabled":false}`))
			return
		}
		status := mgr.GetStatus()
		json.NewEncoder(w).Encode(status)
	}
}
