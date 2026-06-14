package main

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"siteguard/probe/agent/internal/store"
)

// flowFeaturesHandler serves the flow_features table (lzprobe flow-feature
// vectors produced by the flowfeat worker). Supports the usual history
// window/pagination plus structured filters:
//
//	flow_hash  (uint64)  pin to one flow — used by the Hunt-page drawer
//	ip, port, proto      coarse 5-tuple filters
//	search               substring over ip/service/conn_state/uid
//
// Returns 503 {"disabled":true} when ClickHouse is unavailable.
func flowFeaturesHandler(ch *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ch == nil {
			chDisabled(w)
			return
		}
		q := parseHistQuery(r)
		qv := r.URL.Query()
		q.IP = qv.Get("ip")
		q.Proto = qv.Get("proto")
		if v := qv.Get("port"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				q.Port = n
			}
		}
		var flowHash uint64
		if v := strings.TrimSpace(qv.Get("flow_hash")); v != "" {
			if n, err := strconv.ParseUint(v, 10, 64); err == nil {
				flowHash = n
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		items, total, err := ch.QueryFlowFeatures(ctx, q, flowHash)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		histEnvelope(w, items, len(items), total, q)
	}
}
