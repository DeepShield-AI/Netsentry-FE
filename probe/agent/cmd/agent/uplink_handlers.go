package main

import (
	"encoding/json"
	"io"
	"net/http"

	"netsentry/probe/agent/internal/uplink"
)

// uplinkManager is set in main.go when the uplink subsystem is initialized.
var uplinkManager *uplink.Manager

// handleUplinkStatus handles GET /api/uplink/status
func handleUplinkStatus(w http.ResponseWriter, _ *http.Request) {
	if uplinkManager == nil {
		writeJSON(w, http.StatusOK, uplink.UplinkStatus{
			Connected: false,
			Enabled:   false,
		})
		return
	}
	writeJSON(w, http.StatusOK, uplinkManager.Status())
}

// handleUplinkConnect handles POST /api/uplink/connect
func handleUplinkConnect(w http.ResponseWriter, r *http.Request) {
	if uplinkManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "uplink manager not initialized",
		})
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 16*1024))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "read body: " + err.Error()})
		return
	}

	var req uplink.ConnectRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return
	}

	if req.ServerURL == "" || req.APIKey == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "server_url and api_key are required"})
		return
	}

	if err := uplinkManager.Connect(req); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "connected",
		"message": "已连接到 DeepShield Server",
	})
}

// handleUplinkDisconnect handles POST /api/uplink/disconnect
func handleUplinkDisconnect(w http.ResponseWriter, _ *http.Request) {
	if uplinkManager == nil {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}

	if err := uplinkManager.Disconnect(); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "disconnected",
		"message": "已断开 DeepShield Server 连接",
	})
}

// pullHandler is set in main.go when the pull subsystem is initialized.
var pullHandler *uplink.PullHandler

// handlePullQuery handles POST /api/query — server-initiated pull queries.
func handlePullQuery(w http.ResponseWriter, r *http.Request) {
	if pullHandler == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "pull query not available",
		})
		return
	}
	pullHandler.ServeHTTP(w, r)
}
