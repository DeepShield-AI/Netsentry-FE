package analysis

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// RegisterHandlers registers all analysis API endpoints onto the given mux.
func (e *Engine) RegisterHandlers(mux *http.ServeMux) {
	mux.HandleFunc("/analysis/status", e.handleStatus)
	mux.HandleFunc("/analysis/dns-anomalies", e.handleDNSAnomalies)
	mux.HandleFunc("/analysis/beaconing", e.handleBeaconing)
	mux.HandleFunc("/analysis/domain-risk", e.handleDomainRisk)
	mux.HandleFunc("/analysis/incidents", e.handleIncidents)
	mux.HandleFunc("/analysis/daily-stats", e.handleDailyStats)
	mux.HandleFunc("/analysis/run", e.handleRunManual)
}

func (e *Engine) handleStatus(w http.ResponseWriter, _ *http.Request) {
	status := map[string]any{
		"enabled":      e.cfg.Enabled,
		"dns_anomaly":  e.dnsDetector != nil,
		"beaconing":    e.beaconing != nil,
		"domain_risk":  e.domainRisk != nil,
		"correlator":   e.correlator != nil,
		"daily_report": e.dailyReport != nil,
	}
	e.latestMu.RLock()
	status["latest_dns_count"] = len(e.latestDNS)
	status["latest_beaconing_count"] = len(e.latestBeaconing)
	status["latest_domain_risk_count"] = len(e.latestDomainRisk)
	status["latest_incident_count"] = len(e.latestIncidents)
	status["has_daily_stats"] = e.latestDailyStats != nil
	e.latestMu.RUnlock()
	writeJSON(w, http.StatusOK, status)
}

func (e *Engine) handleDNSAnomalies(w http.ResponseWriter, _ *http.Request) {
	results := e.LatestDNSAnomalies()
	if results == nil {
		results = []DNSAnomalyResult{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"count":   len(results),
		"results": results,
	})
}

func (e *Engine) handleBeaconing(w http.ResponseWriter, _ *http.Request) {
	results := e.LatestBeaconing()
	if results == nil {
		results = []BeaconingResult{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"count":   len(results),
		"results": results,
	})
}

func (e *Engine) handleDomainRisk(w http.ResponseWriter, _ *http.Request) {
	results := e.LatestDomainRisk()
	if results == nil {
		results = []DomainRiskScore{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"count":   len(results),
		"results": results,
	})
}

func (e *Engine) handleIncidents(w http.ResponseWriter, _ *http.Request) {
	results := e.LatestIncidents()
	if results == nil {
		results = []IncidentChain{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"count":   len(results),
		"results": results,
	})
}

func (e *Engine) handleDailyStats(w http.ResponseWriter, _ *http.Request) {
	stats := e.LatestDailyStats()
	if stats == nil {
		writeJSON(w, http.StatusOK, map[string]any{"available": false})
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

// handleRunManual triggers a specific analyzer on-demand via POST.
// Query param: ?analyzer=dns_anomaly|beaconing|domain_risk|correlator|daily_report
func (e *Engine) handleRunManual(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"POST required"}`, http.StatusMethodNotAllowed)
		return
	}
	analyzer := r.URL.Query().Get("analyzer")
	if analyzer == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "missing analyzer param",
			"options": "dns_anomaly, beaconing, domain_risk, correlator, daily_report",
		})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	result, err := e.RunManual(ctx, analyzer)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"analyzer": analyzer,
		"result":   result,
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
