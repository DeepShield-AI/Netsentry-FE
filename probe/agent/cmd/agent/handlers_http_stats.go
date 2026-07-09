package main

import (
	"net/http"
	"sort"
	"strconv"

	"netsentry/probe/agent/internal/cache"
	"netsentry/probe/agent/pkg/model"
)

// httpStatsHandler serves GET /recent/http_stats — aggregated HTTP overview + URL stats.
// The dashboard's HTTP概况 and URL统计 tabs consume this endpoint.
func httpStatsHandler(ring *cache.Ring[model.HTTPTransaction]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		items := ring.SnapshotLast(4000)

		var totalReqs int
		var totalSuccess int
		var totalError int
		var totalLatency float64
		var latencyCount int

		srcIPMap := make(map[string]int)
		dstIPMap := make(map[string]int)
		domainMap := make(map[string]int)
		statusMap := make(map[int]int)
		urlMap := make(map[string]*urlStat)

		for _, tx := range items {
			totalReqs++
			if tx.StatusCode >= 200 && tx.StatusCode < 400 {
				totalSuccess++
			} else if tx.StatusCode >= 400 || tx.Timeout {
				totalError++
			}
			if tx.LatencyMs > 0 {
				totalLatency += tx.LatencyMs
				latencyCount++
			}
			srcIPMap[tx.ClientIP]++
			dstIPMap[tx.ServerIP]++
			if tx.Host != "" {
				domainMap[tx.Host]++
			}
			if tx.StatusCode > 0 {
				statusMap[tx.StatusCode]++
			}

			// URL stats aggregation
			urlKey := tx.Host + tx.Path
			if urlKey == "" {
				urlKey = tx.ServerIP + tx.Path
			}
			us, ok := urlMap[urlKey]
			if !ok {
				us = &urlStat{
					URL:    tx.Path,
					Domain: tx.Host,
					Method: tx.Method,
				}
				urlMap[urlKey] = us
			}
			us.Requests++
			us.TotalBytes += int64(tx.RequestSize + tx.ResponseSize)
			us.TotalLatency += tx.LatencyMs
			if tx.StatusCode >= 200 && tx.StatusCode < 400 {
				us.Success++
			} else {
				us.Failure++
			}
			us.LastSeen = tx.RequestTimestamp.Format("2006-01-02 15:04:05")
		}

		avgLatency := 0.0
		if latencyCount > 0 {
			avgLatency = totalLatency / float64(latencyCount)
		}
		successRate := "0%"
		if totalReqs > 0 {
			successRate = strconv.FormatFloat(float64(totalSuccess)/float64(totalReqs)*100, 'f', 1, 64) + "%"
		}

		// Build top-N lists
		topSrcIPs := topNFromMap(srcIPMap, 10)
		topDstIPs := topNFromMap(dstIPMap, 10)
		topDomains := topNFromMap(domainMap, 10)
		topStatus := topNStatusFromMap(statusMap, 10)

		// URL stats sorted by request count
		urlStats := make([]map[string]any, 0, len(urlMap))
		for _, us := range urlMap {
			avgMs := 0.0
			if us.Requests > 0 {
				avgMs = us.TotalLatency / float64(us.Requests)
			}
			urlStats = append(urlStats, map[string]any{
				"url":            us.URL,
				"domain":         us.Domain,
				"method":         us.Method,
				"requests":       us.Requests,
				"success":        us.Success,
				"failure":        us.Failure,
				"total_bytes":    us.TotalBytes,
				"avg_latency_ms": avgMs,
				"last_seen":      us.LastSeen,
			})
		}
		sort.Slice(urlStats, func(i, j int) bool {
			return urlStats[i]["requests"].(int) > urlStats[j]["requests"].(int)
		})
		limit := 100
		if s := r.URL.Query().Get("limit"); s != "" {
			if v, err := strconv.Atoi(s); err == nil && v > 0 {
				limit = v
			}
		}
		if len(urlStats) > limit {
			urlStats = urlStats[:limit]
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"overview": map[string]any{
				"total_requests": totalReqs,
				"success_rate":   successRate,
				"avg_latency_ms": avgLatency,
				"error_requests": totalError,
			},
			"top_src_ips": topSrcIPs,
			"top_dst_ips": topDstIPs,
			"top_domains": topDomains,
			"top_status":  topStatus,
			"url_stats":   urlStats,
		})
	}
}

type urlStat struct {
	URL          string
	Domain       string
	Method       string
	Requests     int
	Success      int
	Failure      int
	TotalBytes   int64
	TotalLatency float64
	LastSeen     string
}

func topNFromMap(m map[string]int, n int) []map[string]any {
	type kv struct {
		Key   string
		Count int
	}
	items := make([]kv, 0, len(m))
	for k, v := range m {
		items = append(items, kv{k, v})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Count > items[j].Count })
	if len(items) > n {
		items = items[:n]
	}
	result := make([]map[string]any, len(items))
	for i, it := range items {
		result[i] = map[string]any{"key": it.Key, "count": it.Count}
	}
	return result
}

func topNStatusFromMap(m map[int]int, n int) []map[string]any {
	type kv struct {
		Code  int
		Count int
	}
	items := make([]kv, 0, len(m))
	for k, v := range m {
		items = append(items, kv{k, v})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Count > items[j].Count })
	if len(items) > n {
		items = items[:n]
	}
	result := make([]map[string]any, len(items))
	for i, it := range items {
		result[i] = map[string]any{"code": strconv.Itoa(it.Code), "count": it.Count}
	}
	return result
}
