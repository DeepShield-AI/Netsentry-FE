package main

// config_sync_handlers.go — HTTP endpoints for config hot-update.

import (
	"context"
	"net/http"
	"time"

	"netsentry/probe/agent/internal/uplink"
)

var globalConfigSync *uplink.ConfigSync

// configSyncStatusHandler returns the current config sync status.
// GET /api/config/sync/status
func configSyncStatusHandler(cs *uplink.ConfigSync) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if cs == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": "config sync not available (uplink not connected)",
			})
			return
		}
		writeJSON(w, http.StatusOK, cs.Status())
	}
}

// configSyncTriggerHandler manually triggers a config fetch from the server.
// POST /api/config/sync/trigger?agent_id=N
func configSyncTriggerHandler(cs *uplink.ConfigSync) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if cs == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": "config sync not available (uplink not connected)",
			})
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		// Get agent ID from uplink manager.
		agentID := uint32(0)
		if uplinkManager != nil {
			st := uplinkManager.Status()
			agentID = st.AgentID
		}
		if agentID == 0 {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": "agent not registered with server",
			})
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()

		if err := cs.FetchAndApply(ctx, agentID); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error": err.Error(),
			})
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"status":   "ok",
			"agent_id": agentID,
		})
	}
}
