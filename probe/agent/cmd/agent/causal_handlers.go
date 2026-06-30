package main

// causal_handlers.go — HTTP endpoints for causal chain queries.

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"siteguard/probe/agent/internal/causal"
)

// causalChainHandler returns the causal chain (DAG) starting from a given
// transaction ID. Performs BFS traversal up to ?depth= (default 10).
//
// GET /causal/chain?tx_id=12345&depth=10
func causalChainHandler(db driver.Conn, tenantID, probeID string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if db == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": "ClickHouse not available",
			})
			return
		}

		txIDStr := r.URL.Query().Get("tx_id")
		if txIDStr == "" {
			http.Error(w, "missing tx_id param", http.StatusBadRequest)
			return
		}
		txID, err := strconv.ParseUint(txIDStr, 10, 64)
		if err != nil {
			http.Error(w, "invalid tx_id", http.StatusBadRequest)
			return
		}

		depth := 10
		if d := r.URL.Query().Get("depth"); d != "" {
			if n, err := strconv.Atoi(d); err == nil && n > 0 && n <= 50 {
				depth = n
			}
		}

		chain, err := causal.ExpandChain(r.Context(), db, tenantID, probeID, txID, depth)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(chain)
	}
}

// causalPatternsHandler returns predefined causal chain patterns.
//
// GET /causal/patterns
func causalPatternsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(causal.PredefinedPatterns)
	}
}

// causalMatchHandler matches a predefined pattern against the causal DAG
// starting from a given transaction ID.
//
// GET /causal/match?tx_id=12345&pattern=DNS%20%E2%86%92%20TCP%20%E2%86%92%20HTTP
func causalMatchHandler(db driver.Conn, tenantID, probeID string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if db == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": "ClickHouse not available",
			})
			return
		}

		txIDStr := r.URL.Query().Get("tx_id")
		if txIDStr == "" {
			http.Error(w, "missing tx_id param", http.StatusBadRequest)
			return
		}
		txID, err := strconv.ParseUint(txIDStr, 10, 64)
		if err != nil {
			http.Error(w, "invalid tx_id", http.StatusBadRequest)
			return
		}

		patternName := r.URL.Query().Get("pattern")
		var pattern *causal.Pattern
		for i := range causal.PredefinedPatterns {
			if causal.PredefinedPatterns[i].Name == patternName {
				pattern = &causal.PredefinedPatterns[i]
				break
			}
		}
		if pattern == nil {
			http.Error(w, "unknown pattern: "+patternName, http.StatusBadRequest)
			return
		}

		matches, err := causal.MatchPattern(r.Context(), db, tenantID, probeID, txID, *pattern)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"pattern":    pattern.Name,
			"root_tx_id": txID,
			"matches":    matches,
			"count":      len(matches),
		})
	}
}
