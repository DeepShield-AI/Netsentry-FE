package main

import (
	"net/http"
	"strconv"

	"siteguard/probe/agent/internal/vpndetect"
)

// Global VPN detector instance, set during startup.
var globalVPNDetector *vpndetect.Detector

// vpnDetectionsHandler serves GET /api/vpn/detections
// Returns recent VPN/proxy/anon detection events.
// Query params:
//   - n: max results (default 100)
//   - type: filter by detection type (vpn/anon/proxy)
//   - confidence: filter by min confidence (high/medium/low)
func vpnDetectionsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if globalVPNDetector == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": "VPN detector not initialized",
			})
			return
		}

		n := 100
		if ns := r.URL.Query().Get("n"); ns != "" {
			if v, err := strconv.Atoi(ns); err == nil && v > 0 {
				n = v
			}
		}

		dets := globalVPNDetector.Recent(n)

		// Optional filters
		typeFilter := r.URL.Query().Get("type")
		confFilter := r.URL.Query().Get("confidence")

		if typeFilter != "" || confFilter != "" {
			filtered := make([]vpndetect.Detection, 0, len(dets))
			for _, d := range dets {
				if typeFilter != "" && string(d.Type) != typeFilter {
					continue
				}
				if confFilter != "" && !confAtLeast(d.Confidence, confFilter) {
					continue
				}
				filtered = append(filtered, d)
			}
			dets = filtered
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"count":      len(dets),
			"detections": dets,
		})
	}
}

// vpnStatsHandler serves GET /api/vpn/stats
// Returns aggregate VPN detection statistics.
func vpnStatsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if globalVPNDetector == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": "VPN detector not initialized",
			})
			return
		}
		writeJSON(w, http.StatusOK, globalVPNDetector.Stats())
	}
}

// confAtLeast returns true if det confidence >= requested min.
func confAtLeast(det vpndetect.Confidence, min string) bool {
	order := map[vpndetect.Confidence]int{
		vpndetect.ConfLow:    1,
		vpndetect.ConfMedium: 2,
		vpndetect.ConfHigh:   3,
	}
	minOrder := order[vpndetect.Confidence(min)]
	detOrder := order[det]
	return detOrder >= minOrder
}

// writeJSON is defined in main.go — shared across all handlers.
