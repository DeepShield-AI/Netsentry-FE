package main

import (
	"encoding/json"
	"net/http"
	"strconv"

	"siteguard/probe/agent/internal/anomaly/mazu"
	"siteguard/probe/agent/internal/trafficstats"
)

func trafficTopDomainsHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("n"))
		if n <= 0 {
			n = 20
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agg.TopDomains(n))
	}
}

func trafficTopAppsHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("n"))
		if n <= 0 {
			n = 20
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agg.TopApps(n))
	}
}

func trafficTopConnectionsHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("n"))
		if n <= 0 {
			n = 20
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agg.TopConnections(n))
	}
}

func trafficOnlineUsersHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agg.OnlineUsers())
	}
}

func trafficBandwidthHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		seconds, _ := strconv.Atoi(r.URL.Query().Get("seconds"))
		if seconds <= 0 {
			seconds = 300
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agg.BandwidthHistory(seconds))
	}
}

func mazuStatusHandler(engine *mazu.Engine) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"enabled":      true,
			"last_summary": engine.LastSummary(),
		})
	}
}
