package main

// HTTP handlers for historical (ClickHouse-backed) transaction queries
// and the rolling Insights aggregation. These routes return 503 when the
// agent is running without a ClickHouse store (Noop fallback).

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"netsentry/probe/agent/internal/store"
	"netsentry/probe/agent/pkg/model"
)

// parseTxQuery extracts shared filter/pagination params from the URL.
// All parameters are optional; defaults are applied by store.TxQuery.
//
//	since/until  RFC3339 timestamps (zero = now-1h / now)
//	q            ILIKE substring on domain (DNS) / host+path (HTTP)
//	timeouts=1   only timed-out rows
//	paired=1     only paired rows (cannot combine with timeouts=1)
//	limit        1..1000, default 100
//	offset       page offset
func parseTxQuery(r *http.Request) store.TxQuery {
	q := store.TxQuery{Search: r.URL.Query().Get("q")}
	if v := r.URL.Query().Get("since"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			q.Since = t
		}
	}
	if v := r.URL.Query().Get("until"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			q.Until = t
		}
	}
	if r.URL.Query().Get("timeouts") == "1" {
		q.OnlyTimeouts = true
	}
	if r.URL.Query().Get("paired") == "1" {
		q.OnlyPaired = true
	}
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			q.Limit = n
		}
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			q.Offset = n
		}
	}
	return q
}

// historyTrafficHandler serves time-bucketed rollups of bandwidth / PPS /
// online-users / new-connections for the NetVisor "系统信息" and "流量概况"
// pages. Query params: range=day|week|month (default day). Response:
// {items:[{timestamp, avg_bps, max_bps, avg_pps, max_pps, new_conns, online_users}]}.
// Returns 503 {disabled:true} when ClickHouse is off.
func historyTrafficHandler(ch *store.ClickHouse, tenantID, probeID string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ch == nil {
			chDisabled(w)
			return
		}
		rng := r.URL.Query().Get("range")
		switch rng {
		case "day", "week", "month":
		default:
			rng = "day"
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		buckets, err := ch.QueryTrafficHistory(ctx, tenantID, probeID, rng)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"range": rng, "items": buckets, "count": len(buckets)})
	}
}

// chDisabled is the standard 503 payload when /history or /insights are
// hit on a Noop-store deployment. The dashboard checks `disabled` to hide
// the "history" tab gracefully.
func chDisabled(w http.ResponseWriter) {
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{
		"disabled": true,
		"reason":   "ClickHouse not configured — start agent with --clickhouse-dsn",
	})
}

func historyDNSTxHandler(ch *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ch == nil {
			chDisabled(w)
			return
		}
		q := parseTxQuery(r)
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		items, total, err := ch.QueryDNSTx(ctx, q)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"count":  len(items),
			"total":  total,
			"limit":  q.Limit,
			"offset": q.Offset,
			"items":  items,
		})
	}
}

func historyHTTPTxHandler(ch *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ch == nil {
			chDisabled(w)
			return
		}
		q := parseTxQuery(r)
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		items, total, err := ch.QueryHTTPTx(ctx, q)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"count":  len(items),
			"total":  total,
			"limit":  q.Limit,
			"offset": q.Offset,
			"items":  items,
		})
	}
}

// historyHTTPStatsHandler serves GET /history/http_stats — aggregated HTTP
// overview + URL stats from ClickHouse over an arbitrary time range.
// Query params: since, until (RFC3339), q (search filter).
func historyHTTPStatsHandler(ch *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ch == nil {
			chDisabled(w)
			return
		}
		q := parseTxQuery(r)
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		result, err := ch.QueryHTTPStats(ctx, q)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"overview": map[string]any{
				"total_requests": result.TotalRequests,
				"success_rate":   result.SuccessRate,
				"avg_latency_ms": result.AvgLatencyMs,
				"error_requests": result.ErrorRequests,
			},
			"top_src_ips": result.TopSrcIPs,
			"top_dst_ips": result.TopDstIPs,
			"top_domains": result.TopDomains,
			"top_status":  result.TopStatus,
			"url_stats":   result.URLStats,
		})
	}
}

// parseHistQuery extracts shared filter/pagination params for the
// per-protocol session + alert history endpoints.
//
//	since/until  RFC3339 timestamps (zero = now-24h / now)
//	q            substring filter (columns depend on the table)
//	dir          direction filter: inbound/outbound/internal/unknown
//	level        alerts only: info/warning/error/critical
//	limit        1..1000, default 100
//	offset       page offset
func parseHistQuery(r *http.Request) store.HistQuery {
	q := store.HistQuery{
		Search:    r.URL.Query().Get("q"),
		Direction: r.URL.Query().Get("dir"),
		Level:     r.URL.Query().Get("level"),
	}
	if v := r.URL.Query().Get("since"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			q.Since = t
		}
	}
	if v := r.URL.Query().Get("until"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			q.Until = t
		}
	}
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			q.Limit = n
		}
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			q.Offset = n
		}
	}
	return q
}

// histEnvelope writes the standard paginated history payload.
func histEnvelope(w http.ResponseWriter, items any, count int, total uint64, q store.HistQuery) {
	writeJSON(w, http.StatusOK, map[string]any{
		"count":  count,
		"total":  total,
		"limit":  q.Limit,
		"offset": q.Offset,
		"items":  items,
	})
}

// historyFlowsHandler serves paginated session_flows.
func historyFlowsHandler(ch *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ch == nil {
			chDisabled(w)
			return
		}
		q := parseHistQuery(r)
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		items, total, err := ch.QueryFlows(ctx, q)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		histEnvelope(w, items, len(items), total, q)
	}
}

// huntHandler serves the forensic "Hunt" query over session_flows: shared
// time/pagination params plus structured field filters (ip/port/proto/
// app_proto/category/process/risk). Each result row carries the five-tuple +
// flow_hash so the dashboard can pull the matching full traffic via
// /pcap/sessions.
func huntHandler(ch *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ch == nil {
			chDisabled(w)
			return
		}
		q := parseHistQuery(r)
		qv := r.URL.Query()
		q.IP = qv.Get("ip")
		q.Proto = qv.Get("proto")
		q.AppProto = qv.Get("app_proto")
		q.Category = qv.Get("category")
		q.Process = qv.Get("process")
		q.RiskBit = -1
		if v := qv.Get("risk_bit"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				q.RiskBit = n
			}
		}
		q.RiskOnly = qv.Get("risk_only") == "1"
		if v := qv.Get("port"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				q.Port = n
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		items, total, err := ch.HuntFlows(ctx, q)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		histEnvelope(w, items, len(items), total, q)
	}
}

// sessionHistoryHandler builds a handler for one of the *_sessions tables
// using the provided query function. Keeps DNS/HTTP/TLS/ICMP DRY.
func sessionHistoryHandler(
	ch *store.ClickHouse,
	queryFn func(*store.ClickHouse, context.Context, store.HistQuery) ([]*model.Session, uint64, error),
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ch == nil {
			chDisabled(w)
			return
		}
		q := parseHistQuery(r)
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		items, total, err := queryFn(ch, ctx, q)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		histEnvelope(w, items, len(items), total, q)
	}
}

// historyAlertsHandler serves paginated alert_logs.
func historyAlertsHandler(ch *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ch == nil {
			chDisabled(w)
			return
		}
		q := parseHistQuery(r)
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		items, total, err := ch.QueryAlerts(ctx, q)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		histEnvelope(w, items, len(items), total, q)
	}
}

// parseL2Query extracts filter/pagination params for /history/l2frames.
//
//	since/until  RFC3339 timestamps
//	q            substring on MAC / IP
//	l2proto      exact l2_proto enum (omit/empty = all)
//	ipv          4 / 6 (omit = all)
//	only_l2=1    only pure-L2 frames (has_l3 = 0)
//	limit        1..1000, default 100
//	offset       page offset
func parseL2Query(r *http.Request) store.L2Query {
	q := store.L2Query{Search: r.URL.Query().Get("q"), L2Proto: -1}
	if v := r.URL.Query().Get("since"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			q.Since = t
		}
	}
	if v := r.URL.Query().Get("until"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			q.Until = t
		}
	}
	if v := r.URL.Query().Get("l2proto"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			q.L2Proto = n
		}
	}
	if v := r.URL.Query().Get("ipv"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			q.IPVersion = n
		}
	}
	if r.URL.Query().Get("only_l2") == "1" {
		q.OnlyL2 = true
	}
	if r.URL.Query().Get("only_l3") == "1" {
		q.OnlyL3 = true
	}
	if v := r.URL.Query().Get("media"); v != "" {
		q.Media = v
	}
	if v := r.URL.Query().Get("mac"); v != "" {
		q.MAC = v
	}
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			q.Limit = n
		}
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			q.Offset = n
		}
	}
	return q
}

// historyL2FramesHandler serves paginated link-layer frames from the
// l2_frames table. Returns 503 {disabled:true} when ClickHouse is off.
func historyL2FramesHandler(ch *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ch == nil {
			chDisabled(w)
			return
		}
		q := parseL2Query(r)
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		items, total, err := ch.QueryL2Frames(ctx, q)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"count":  len(items),
			"total":  total,
			"limit":  q.Limit,
			"offset": q.Offset,
			"items":  items,
		})
	}
}

// historyL2StatsHandler serves time-windowed link-layer KPIs + chart series
// (total/broadcast/multicast/vlan/arp/unique-mac, L2-proto distribution, top
// MACs) aggregated from l2_frames. Returns 503 {disabled:true} when off.
// Honours since/until/q (pagination ignored).
func historyL2StatsHandler(ch *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ch == nil {
			chDisabled(w)
			return
		}
		q := parseL2Query(r)
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		out, err := ch.QueryL2Stats(ctx, q)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// historyL2TimeseriesHandler serves a time-bucketed link-layer trend (frames/
// bytes/broadcast/multicast/arp per bucket) for the selected window. Bucket
// width via ?bucket=<seconds> (0/omit = auto ~60 buckets). All l2 filters
// (media/l2proto/mac/q/only_l2/only_l3) apply, so it also powers the per-
// address trend. Returns 503 {disabled:true} when ClickHouse is off.
func historyL2TimeseriesHandler(ch *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ch == nil {
			chDisabled(w)
			return
		}
		q := parseL2Query(r)
		bucket := 0
		if v := r.URL.Query().Get("bucket"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				bucket = n
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		buckets, err := ch.QueryL2Timeseries(ctx, q, bucket)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"buckets": buckets})
	}
}

// historyL2ConversationsHandler serves unordered MAC-pair conversations
// (endpoint A<->B with frames/bytes/last-seen) for the selected window.
// ?limit=<n> (default 50). Returns 503 {disabled:true} when ClickHouse off.
func historyL2ConversationsHandler(ch *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ch == nil {
			chDisabled(w)
			return
		}
		q := parseL2Query(r)
		limit := 0
		if v := r.URL.Query().Get("limit"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				limit = n
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		items, err := ch.QueryL2Conversations(ctx, q, limit)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "count": len(items)})
	}
}

// insightsHandler returns rolling p50/p95/error-rate plus top-N
// leaderboards over a window controlled by ?window=5m (default 5m).
// Output schema is store.Insights.
func insightsHandler(ch *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ch == nil {
			chDisabled(w)
			return
		}
		win := 5 * time.Minute
		if v := r.URL.Query().Get("window"); v != "" {
			if d, err := time.ParseDuration(v); err == nil && d > 0 && d <= 30*24*time.Hour {
				win = d
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		out, err := ch.TxInsights(ctx, win)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// overviewStatsHandler returns network/transport/application layer aggregate
// stats from session_flows. ?window=1h (default 1h, max 30d).
func overviewStatsHandler(ch *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ch == nil {
			chDisabled(w)
			return
		}
		win := 1 * time.Hour
		if v := r.URL.Query().Get("window"); v != "" {
			if d, err := time.ParseDuration(v); err == nil && d > 0 && d <= 30*24*time.Hour {
				win = d
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		out, err := ch.QueryOverviewStats(ctx, win)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}
