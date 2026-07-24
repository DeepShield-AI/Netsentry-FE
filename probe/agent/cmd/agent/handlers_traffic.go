package main

import (
	"encoding/json"
	"net/http"
	"strconv"

	"netsentry/probe/agent/internal/intel"
	"netsentry/probe/agent/internal/trafficstats"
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

func trafficBandwidthByCategoryHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	type catMeta struct {
		Key   string `json:"key"`
		Label string `json:"label"`
		Color string `json:"color"`
	}
	type catPoint struct {
		Ts    string `json:"ts"`
		Value uint64 `json:"value"`
	}
	type response struct {
		Categories []catMeta             `json:"categories"`
		Series     map[string][]catPoint `json:"series"`      // key → bits time series
		PktSeries  map[string][]catPoint `json:"pkt_series"`  // key → packets time series
		ConnSeries map[string][]catPoint `json:"conn_series"` // key → connections time series
	}

	// Static category metadata matching the Vue traffic-categories.
	catLabels := map[string]catMeta{
		"unknown":  {Key: "unknown", Label: "未知流量", Color: "#c0c4cc"},
		"common":   {Key: "common", Label: "常用协议", Color: "#5470c6"},
		"p2p":      {Key: "p2p", Label: "P2P下载", Color: "#c23531"},
		"tv":       {Key: "tv", Label: "网络电视", Color: "#fac858"},
		"social":   {Key: "social", Label: "社交", Color: "#ee6666"},
		"stream":   {Key: "stream", Label: "流媒体", Color: "#9a60b4"},
		"voip":     {Key: "voip", Label: "网络电话", Color: "#73c0de"},
		"game":     {Key: "game", Label: "网络游戏", Color: "#fc8452"},
		"finance":  {Key: "finance", Label: "金融财经", Color: "#6b4c9a"},
		"business": {Key: "business", Label: "商业系统", Color: "#3d5a80"},
		"other":    {Key: "other", Label: "其它", Color: "#36cfc9"},
		"http":     {Key: "http", Label: "HTTP协议", Color: "#5b9bd5"},
		"mobile":   {Key: "mobile", Label: "移动应用", Color: "#91cc75"},
		"custom":   {Key: "custom", Label: "自定义协议", Color: "#d4b106"},
	}

	return func(w http.ResponseWriter, r *http.Request) {
		seconds, _ := strconv.Atoi(r.URL.Query().Get("seconds"))
		if seconds <= 0 {
			seconds = 300
		}
		samples := agg.BandwidthHistoryByCategory(seconds)

		// Build per-category time series for bytes (→ bits), packets, and connections.
		series := make(map[string][]catPoint)
		pktSeries := make(map[string][]catPoint)
		connSeries := make(map[string][]catPoint)
		for _, cat := range trafficstats.AllCategories {
			series[cat] = nil
			pktSeries[cat] = nil
			connSeries[cat] = nil
		}
		for _, s := range samples {
			ts := s.Timestamp.UTC().Format("2006-01-02T15:04:05Z")
			for cat, bytes := range s.ByCategory {
				series[cat] = append(series[cat], catPoint{Ts: ts, Value: bytes * 8}) // bytes → bits
			}
			for cat, pkts := range s.PktByCategory {
				pktSeries[cat] = append(pktSeries[cat], catPoint{Ts: ts, Value: pkts})
			}
			for cat, conns := range s.ConnByCategory {
				connSeries[cat] = append(connSeries[cat], catPoint{Ts: ts, Value: conns})
			}
		}

		// Build ordered categories list.
		cats := make([]catMeta, 0, len(trafficstats.AllCategories))
		for _, k := range trafficstats.AllCategories {
			if m, ok := catLabels[k]; ok {
				cats = append(cats, m)
			}
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response{
			Categories: cats,
			Series:     series,
			PktSeries:  pktSeries,
			ConnSeries: connSeries,
		})
	}
}

func trafficKeyProtocolsHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		proto := r.URL.Query().Get("proto")
		if proto == "" {
			proto = "TCP"
		}
		seconds, _ := strconv.Atoi(r.URL.Query().Get("seconds"))
		if seconds <= 0 {
			seconds = 300
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agg.GetProtocolStats(proto, seconds))
	}
}

func pqOverviewHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		seconds, _ := strconv.Atoi(r.URL.Query().Get("seconds"))
		if seconds <= 0 {
			seconds = 300
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agg.GetPqOverview(seconds))
	}
}

func pqDiagnosisHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		seconds, _ := strconv.Atoi(r.URL.Query().Get("seconds"))
		if seconds <= 0 {
			seconds = 300
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agg.GetPqDiagnosis(seconds))
	}
}

func pqSessionsHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 100
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agg.GetPqSessions(limit))
	}
}

func pqAppLatencyHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agg.GetAppLatency())
	}
}

func pqRetransmissionHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	type response struct {
		Entries []trafficstats.RetransmitEntry  `json:"entries"`
		Samples []trafficstats.RetransmitSample `json:"samples"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		seconds, _ := strconv.Atoi(r.URL.Query().Get("seconds"))
		if seconds <= 0 {
			seconds = 300
		}
		entries, samples := agg.GetRetransmissionStats(seconds)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response{Entries: entries, Samples: samples})
	}
}

// ─── Security analytics handlers ─────────────────────────────────────────────

func certAnalysisHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 100
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"stats":  agg.GetCertStats(),
			"recent": agg.GetRecentCerts(limit),
		})
	}
}

func passiveDomainsHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 200
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"count": len(agg.GetPassiveDomains(0)),
			"items": agg.GetPassiveDomains(limit),
		})
	}
}

func crossBorderHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 100
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"items": agg.GetCrossBorderEntries(limit),
		})
	}
}

func dnsTunnelHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 50
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"items": agg.GetDNSTunnelSuspects(limit),
		})
	}
}

func ipProfileHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip := r.URL.Query().Get("ip")
		w.Header().Set("Content-Type", "application/json")
		if ip != "" {
			profile := agg.GetIPProfile(ip)
			if profile == nil {
				json.NewEncoder(w).Encode(map[string]any{"found": false})
			} else {
				json.NewEncoder(w).Encode(map[string]any{"found": true, "profile": profile})
			}
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 100
		}
		json.NewEncoder(w).Encode(map[string]any{
			"items": agg.GetTopIPs(limit),
		})
	}
}

func domainProfileHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		domain := r.URL.Query().Get("domain")
		w.Header().Set("Content-Type", "application/json")
		if domain != "" {
			profile := agg.GetDomainProfile(domain)
			if profile == nil {
				json.NewEncoder(w).Encode(map[string]any{"found": false})
			} else {
				json.NewEncoder(w).Encode(map[string]any{"found": true, "profile": profile})
			}
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 100
		}
		json.NewEncoder(w).Encode(map[string]any{
			"items": agg.GetTopDomainProfiles(limit),
		})
	}
}

func domainRealtimeHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 500
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agg.GetDomainRealtime(limit))
	}
}

func domainAnalysisHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		domain := r.URL.Query().Get("domain")
		w.Header().Set("Content-Type", "application/json")
		if domain == "" {
			json.NewEncoder(w).Encode(map[string]any{"found": false})
			return
		}
		result := agg.GetDomainAnalysis(domain)
		if result == nil {
			json.NewEncoder(w).Encode(map[string]any{"found": false})
		} else {
			json.NewEncoder(w).Encode(map[string]any{"found": true, "analysis": result})
		}
	}
}

func domainHistoryHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 500
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agg.GetDomainHistory(limit))
	}
}

func domainOverviewHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		domain := r.URL.Query().Get("domain")
		w.Header().Set("Content-Type", "application/json")
		if domain == "" {
			json.NewEncoder(w).Encode(map[string]any{"found": false})
			return
		}
		result := agg.GetDomainOverview(domain)
		if result == nil {
			json.NewEncoder(w).Encode(map[string]any{"found": false})
		} else {
			json.NewEncoder(w).Encode(map[string]any{"found": true, "overview": result})
		}
	}
}

func domainDeltaHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		start1, _ := strconv.ParseInt(q.Get("start1"), 10, 64)
		end1, _ := strconv.ParseInt(q.Get("end1"), 10, 64)
		start2, _ := strconv.ParseInt(q.Get("start2"), 10, 64)
		end2, _ := strconv.ParseInt(q.Get("end2"), 10, 64)
		limit, _ := strconv.Atoi(q.Get("limit"))
		if limit <= 0 {
			limit = 500
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agg.GetDomainDelta(start1, end1, start2, end2, limit))
	}
}

func domainTrendHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agg.GetDomainTrend())
	}
}

func domainDeltaAnalysisHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		domain := q.Get("domain")
		start1, _ := strconv.ParseInt(q.Get("start1"), 10, 64)
		end1, _ := strconv.ParseInt(q.Get("end1"), 10, 64)
		start2, _ := strconv.ParseInt(q.Get("start2"), 10, 64)
		end2, _ := strconv.ParseInt(q.Get("end2"), 10, 64)
		w.Header().Set("Content-Type", "application/json")
		if domain == "" {
			json.NewEncoder(w).Encode(map[string]any{"found": false})
			return
		}
		result := agg.GetDomainDeltaAnalysis(domain, start1, end1, start2, end2)
		if result == nil {
			json.NewEncoder(w).Encode(map[string]any{"found": false})
		} else {
			json.NewEncoder(w).Encode(map[string]any{"found": true, "analysis": result})
		}
	}
}

func trafficAppBandwidthHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		app := r.URL.Query().Get("app")
		if app == "" {
			http.Error(w, "missing app parameter", http.StatusBadRequest)
			return
		}
		seconds, _ := strconv.Atoi(r.URL.Query().Get("seconds"))
		if seconds <= 0 {
			seconds = 300
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agg.AppBandwidthHistory(app, seconds))
	}
}

// trafficProtocolStatsHandler returns aggregated stats for all protocols/apps.
// Response: [{key, bytes, bytes_in, bytes_out, packets, sessions, first_seen, last_seen}, ...]
func trafficProtocolStatsHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("n"))
		if n <= 0 {
			n = 200
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agg.TopApps(n))
	}
}

func trafficAppOnlineUsersHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		app := r.URL.Query().Get("app")
		if app == "" {
			http.Error(w, "missing app parameter", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agg.OnlineUsersByApp(app))
	}
}

func trafficAppTopConnectionsHandler(agg *trafficstats.Aggregator) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		app := r.URL.Query().Get("app")
		if app == "" {
			http.Error(w, "missing app parameter", http.StatusBadRequest)
			return
		}
		n, _ := strconv.Atoi(r.URL.Query().Get("n"))
		if n <= 0 {
			n = 50
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(agg.TopConnectionsByApp(app, n))
	}
}

func intelHitsHandler(enricher *intel.Enricher) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if enricher == nil {
			json.NewEncoder(w).Encode(map[string]any{
				"enabled": false,
				"hits":    []intel.IntelHit{},
			})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"enabled": true,
			"hits":    enricher.RecentHits(),
		})
	}
}
