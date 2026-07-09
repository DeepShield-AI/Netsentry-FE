// clickhouse_query.go — read-side helpers on top of *ClickHouse.
//
// Unlike the Push* hot path, queries here are issued synchronously from
// HTTP handlers. They are NOT part of the Store interface (Noop returns
// no rows), so callers must hold a concrete *ClickHouse.

package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"netsentry/probe/agent/pkg/model"
)

// TxQuery filters and pagination for QueryDNSTx / QueryHTTPTx.
type TxQuery struct {
	Since        time.Time // inclusive lower bound on query_ts / request_ts
	Until        time.Time // exclusive upper bound; zero = now
	Search       string    // ILIKE substring on domain (DNS) or host+path (HTTP)
	OnlyTimeouts bool
	OnlyPaired   bool
	Limit        int // 1..1000, default 100
	Offset       int
}

// applyDefaults clamps user input to safe bounds.
func (q *TxQuery) applyDefaults() {
	if q.Limit <= 0 || q.Limit > 1000 {
		q.Limit = 100
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	if q.Until.IsZero() {
		q.Until = time.Now().Add(1 * time.Minute) // tiny slack for clock skew
	}
	if q.Since.IsZero() {
		q.Since = q.Until.Add(-1 * time.Hour)
	}
}

// QueryDNSTx returns historical DNS transactions matching `q`, plus the
// total count for the same filter (for pagination). All rows are filtered
// to the agent's own (tenant_id, probe_id) so multi-probe deployments
// don't bleed.
func (c *ClickHouse) QueryDNSTx(ctx context.Context, q TxQuery) ([]*model.DNSTransaction, uint64, error) {
	q.applyDefaults()

	where, args := dnsWhere(c.cfg, q)

	// total count first (cheap with the (tenant,probe,query_ts) primary key)
	var total uint64
	if err := c.conn.QueryRow(ctx,
		"SELECT count() FROM netsentry.dns_transactions "+where, args...,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("dns_tx count: %w", err)
	}

	rowsQ := "SELECT query_ts, response_ts, latency_ms, client_ip, server_ip, server_port, " +
		"txid, domain, query_type, rcode, rcode_text, response_ips, timeout, process_pid, process_name " +
		"FROM netsentry.dns_transactions " + where +
		" ORDER BY query_ts DESC LIMIT ? OFFSET ?"
	args = append(args, q.Limit, q.Offset)

	rows, err := c.conn.Query(ctx, rowsQ, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("dns_tx query: %w", err)
	}
	defer rows.Close()

	out := make([]*model.DNSTransaction, 0, q.Limit)
	for rows.Next() {
		var (
			tx       model.DNSTransaction
			cIP, sIP string
			ipsRaw   []string
			tmo      uint8
			latency  float32
			rcode    uint8
		)
		if err := rows.Scan(
			&tx.QueryTimestamp, &tx.ResponseTimestamp, &latency,
			&cIP, &sIP, &tx.ServerPort,
			&tx.TxID, &tx.Domain, &tx.QueryType, &rcode, &tx.RcodeText,
			&ipsRaw, &tmo, &tx.ProcessPID, &tx.ProcessName,
		); err != nil {
			return nil, 0, fmt.Errorf("dns_tx scan: %w", err)
		}
		tx.ClientIP = cIP
		tx.ServerIP = sIP
		tx.LatencyMs = float64(latency)
		tx.Rcode = int(rcode)
		tx.Timeout = tmo != 0
		if len(ipsRaw) > 0 {
			tx.ResponseIPs = ipsRaw
		}
		out = append(out, &tx)
	}
	return out, total, rows.Err()
}

// QueryHTTPTx returns historical HTTP transactions matching `q`.
func (c *ClickHouse) QueryHTTPTx(ctx context.Context, q TxQuery) ([]*model.HTTPTransaction, uint64, error) {
	q.applyDefaults()

	where, args := httpWhere(c.cfg, q)

	var total uint64
	if err := c.conn.QueryRow(ctx,
		"SELECT count() FROM netsentry.http_transactions "+where, args...,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("http_tx count: %w", err)
	}

	rowsQ := "SELECT request_ts, response_ts, latency_ms, client_ip, server_ip, server_port, " +
		"method, host, path, user_agent, status_code, response_content_type, " +
		"request_size, response_size, timeout, process_pid, process_name " +
		"FROM netsentry.http_transactions " + where +
		" ORDER BY request_ts DESC LIMIT ? OFFSET ?"
	args = append(args, q.Limit, q.Offset)

	rows, err := c.conn.Query(ctx, rowsQ, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("http_tx query: %w", err)
	}
	defer rows.Close()

	out := make([]*model.HTTPTransaction, 0, q.Limit)
	for rows.Next() {
		var (
			tx       model.HTTPTransaction
			cIP, sIP string
			tmo      uint8
			latency  float32
			status   uint16
			reqSize  uint32
			respSize uint32
		)
		if err := rows.Scan(
			&tx.RequestTimestamp, &tx.ResponseTimestamp, &latency,
			&cIP, &sIP, &tx.ServerPort,
			&tx.Method, &tx.Host, &tx.Path, &tx.UserAgent,
			&status, &tx.ResponseContentType, &reqSize, &respSize,
			&tmo, &tx.ProcessPID, &tx.ProcessName,
		); err != nil {
			return nil, 0, fmt.Errorf("http_tx scan: %w", err)
		}
		tx.ClientIP = cIP
		tx.ServerIP = sIP
		tx.LatencyMs = float64(latency)
		tx.StatusCode = int(status)
		tx.RequestSize = int(reqSize)
		tx.ResponseSize = int(respSize)
		tx.Timeout = tmo != 0
		out = append(out, &tx)
	}
	return out, total, rows.Err()
}

// dnsWhere builds the WHERE clause + args bag shared by count and SELECT.
func dnsWhere(cfg Config, q TxQuery) (string, []any) {
	clauses := []string{
		"tenant_id = ?", "probe_id = ?",
		"query_ts >= ?", "query_ts < ?",
	}
	args := []any{cfg.TenantID, cfg.ProbeID, q.Since, q.Until}
	if s := strings.TrimSpace(q.Search); s != "" {
		clauses = append(clauses, "positionCaseInsensitive(domain, ?) > 0")
		args = append(args, s)
	}
	if q.OnlyTimeouts {
		clauses = append(clauses, "timeout = 1")
	} else if q.OnlyPaired {
		clauses = append(clauses, "timeout = 0")
	}
	return "WHERE " + strings.Join(clauses, " AND "), args
}

// httpWhere mirrors dnsWhere for the HTTP transactions table.
func httpWhere(cfg Config, q TxQuery) (string, []any) {
	clauses := []string{
		"tenant_id = ?", "probe_id = ?",
		"request_ts >= ?", "request_ts < ?",
	}
	args := []any{cfg.TenantID, cfg.ProbeID, q.Since, q.Until}
	if s := strings.TrimSpace(q.Search); s != "" {
		// Match against host or path concat — cheap with mat-view-less table.
		clauses = append(clauses,
			"(positionCaseInsensitive(host, ?) > 0 OR positionCaseInsensitive(path, ?) > 0)")
		args = append(args, s, s)
	}
	if q.OnlyTimeouts {
		clauses = append(clauses, "timeout = 1")
	} else if q.OnlyPaired {
		clauses = append(clauses, "timeout = 0")
	}
	return "WHERE " + strings.Join(clauses, " AND "), args
}

// ───── HTTP aggregated stats query ────────────────────────────────────────

// HTTPStatsResult holds aggregated HTTP stats from ClickHouse.
type HTTPStatsResult struct {
	TotalRequests int          `json:"total_requests"`
	SuccessRate   string       `json:"success_rate"`
	AvgLatencyMs  float64      `json:"avg_latency_ms"`
	ErrorRequests int          `json:"error_requests"`
	TopSrcIPs     []KV         `json:"top_src_ips"`
	TopDstIPs     []KV         `json:"top_dst_ips"`
	TopDomains    []KV         `json:"top_domains"`
	TopStatus     []KV         `json:"top_status"`
	URLStats      []URLStatRow `json:"url_stats"`
}

type KV struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
}

type URLStatRow struct {
	URL        string  `json:"url"`
	Domain     string  `json:"domain"`
	Method     string  `json:"method"`
	Requests   int     `json:"requests"`
	Success    int     `json:"success"`
	Failure    int     `json:"failure"`
	TotalBytes int64   `json:"total_bytes"`
	AvgLatency float64 `json:"avg_latency_ms"`
	LastSeen   string  `json:"last_seen"`
}

// QueryHTTPStats aggregates HTTP transaction stats over a time range.
func (c *ClickHouse) QueryHTTPStats(ctx context.Context, q TxQuery) (*HTTPStatsResult, error) {
	q.applyDefaults()
	where, args := httpWhere(c.cfg, q)

	res := &HTTPStatsResult{}

	// KPIs
	kpiQ := "SELECT count() AS total, " +
		"countIf(status_code >= 200 AND status_code < 400) AS success, " +
		"countIf(status_code >= 400 OR timeout = 1) AS errors, " +
		"avg(if(latency_ms > 0, latency_ms, NULL)) AS avg_lat " +
		"FROM netsentry.http_transactions " + where
	var total, success, errors uint64
	var avgLat *float64
	if err := c.conn.QueryRow(ctx, kpiQ, args...).Scan(&total, &success, &errors, &avgLat); err != nil {
		return nil, fmt.Errorf("http_stats kpi: %w", err)
	}
	res.TotalRequests = int(total)
	res.ErrorRequests = int(errors)
	if avgLat != nil {
		res.AvgLatencyMs = *avgLat
	}
	if total > 0 {
		res.SuccessRate = fmt.Sprintf("%.1f%%", float64(success)/float64(total)*100)
	} else {
		res.SuccessRate = "0%"
	}

	// Top source IPs
	res.TopSrcIPs = c.topNQuery(ctx, "client_ip", "netsentry.http_transactions", where, args, 10)
	// Top dest IPs
	res.TopDstIPs = c.topNQuery(ctx, "server_ip", "netsentry.http_transactions", where, args, 10)
	// Top domains
	res.TopDomains = c.topNQuery(ctx, "host", "netsentry.http_transactions", where+" AND host != ''", args, 10)
	// Top status codes
	res.TopStatus = c.topNQuery(ctx, "toString(status_code)", "netsentry.http_transactions", where+" AND status_code > 0", args, 10)

	// URL stats
	urlQ := "SELECT host, path, method, count() AS reqs, " +
		"countIf(status_code >= 200 AND status_code < 400) AS ok, " +
		"countIf(status_code >= 400 OR timeout = 1) AS err, " +
		"sum(request_size + response_size) AS bytes, " +
		"avg(if(latency_ms > 0, latency_ms, NULL)) AS lat, " +
		"max(request_ts) AS last " +
		"FROM netsentry.http_transactions " + where +
		" GROUP BY host, path, method ORDER BY reqs DESC LIMIT 100"
	rows, err := c.conn.Query(ctx, urlQ, args...)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var u URLStatRow
			var lat *float64
			var bytes uint64
			var lastTs time.Time
			if err := rows.Scan(&u.Domain, &u.URL, &u.Method, &u.Requests, &u.Success, &u.Failure, &bytes, &lat, &lastTs); err != nil {
				break
			}
			u.TotalBytes = int64(bytes)
			if lat != nil {
				u.AvgLatency = *lat
			}
			u.LastSeen = lastTs.Format("2006-01-02 15:04:05")
			res.URLStats = append(res.URLStats, u)
		}
	}

	return res, nil
}

// topNQuery is a helper that runs a GROUP BY + ORDER BY count DESC.
func (c *ClickHouse) topNQuery(ctx context.Context, field, table, where string, args []any, limit int) []KV {
	q := fmt.Sprintf("SELECT %s AS k, count() AS c FROM %s %s GROUP BY k ORDER BY c DESC LIMIT %d", field, table, where, limit)
	rows, err := c.conn.Query(ctx, q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []KV
	for rows.Next() {
		var kv KV
		if err := rows.Scan(&kv.Key, &kv.Count); err != nil {
			break
		}
		out = append(out, kv)
	}
	return out
}

// ───── L2 frames query ────────────────────────────────────────────────────

// L2Query filters and paginates QueryL2Frames.
type L2Query struct {
	Since     time.Time // inclusive lower bound on timestamp
	Until     time.Time // exclusive upper bound; zero = now
	Search    string    // ILIKE substring on MAC / IP
	L2Proto   int       // -1 = all; else exact l2_proto enum value
	IPVersion int       // 0 = all; 4 / 6 to filter by IP version
	OnlyL2    bool      // true = only pure-L2 frames (has_l3 = 0)
	OnlyL3    bool      // true = only data frames carrying L3 (has_l3 = 1)
	Media     string    // "" = all; else exact link medium (ethernet/wifi/cellular/...)
	MAC       string    // "" = all; else frames where src_mac OR dst_mac = MAC
	Limit     int       // 1..1000, default 100
	Offset    int
}

func (q *L2Query) applyDefaults() {
	if q.Limit <= 0 || q.Limit > 1000 {
		q.Limit = 100
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	if q.Until.IsZero() {
		q.Until = time.Now().Add(1 * time.Minute)
	}
	if q.Since.IsZero() {
		q.Since = q.Until.Add(-1 * time.Hour)
	}
}

// l2Where builds the shared WHERE clause + args for count and SELECT.
func l2Where(cfg Config, q L2Query) (string, []any) {
	clauses := []string{
		"tenant_id = ?", "probe_id = ?",
		"timestamp >= ?", "timestamp < ?",
	}
	args := []any{cfg.TenantID, cfg.ProbeID, q.Since, q.Until}
	if q.L2Proto >= 0 {
		clauses = append(clauses, "l2_proto = ?")
		args = append(args, uint8(q.L2Proto))
	}
	if q.IPVersion == 4 || q.IPVersion == 6 {
		clauses = append(clauses, "ip_version = ?")
		args = append(args, uint8(q.IPVersion))
	}
	if q.OnlyL2 {
		clauses = append(clauses, "has_l3 = 0")
	}
	if q.OnlyL3 {
		clauses = append(clauses, "has_l3 = 1")
	}
	if m := strings.TrimSpace(q.Media); m != "" {
		clauses = append(clauses, "media = ?")
		args = append(args, m)
	}
	if mac := strings.TrimSpace(q.MAC); mac != "" {
		clauses = append(clauses, "(src_mac = ? OR dst_mac = ?)")
		args = append(args, mac, mac)
	}
	if s := strings.TrimSpace(q.Search); s != "" {
		clauses = append(clauses,
			"(positionCaseInsensitive(src_mac, ?) > 0 OR positionCaseInsensitive(dst_mac, ?) > 0 "+
				"OR positionCaseInsensitive(src_ip, ?) > 0 "+
				"OR positionCaseInsensitive(dst_ip, ?) > 0)")
		args = append(args, s, s, s, s)
	}
	return "WHERE " + strings.Join(clauses, " AND "), args
}

// QueryL2Frames returns historical link-layer frames matching `q`, plus the
// total count for the same filter (for pagination). Results are mapped back
// into model.Flow so the dashboard reuses the same row shape as /recent/*.
func (c *ClickHouse) QueryL2Frames(ctx context.Context, q L2Query) ([]*model.Flow, uint64, error) {
	q.applyDefaults()
	where, args := l2Where(c.cfg, q)

	var total uint64
	if err := c.conn.QueryRow(ctx,
		"SELECT count() FROM netsentry.l2_frames "+where, args...,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("l2_frames count: %w", err)
	}

	rowsQ := "SELECT timestamp, flow_hash, src_mac, dst_mac, ether_type, inner_ether_type, " +
		"l2_proto, vlan_id, vlan_depth, is_broadcast, is_multicast, has_l3, " +
		"l3_proto, icmpv6_type, ipv6_ext_mask, src_ip, dst_ip, src_port, dst_port, " +
		"protocol, packet_count, bytes_count, session_type, media " +
		"FROM netsentry.l2_frames " + where +
		" ORDER BY timestamp DESC LIMIT ? OFFSET ?"
	args = append(args, q.Limit, q.Offset)

	rows, err := c.conn.Query(ctx, rowsQ, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("l2_frames query: %w", err)
	}
	defer rows.Close()

	out := make([]*model.Flow, 0, q.Limit)
	for rows.Next() {
		var (
			f                   model.Flow
			srcIP, dstIP        string
			bcast, mcast, hasL3 uint8
		)
		if err := rows.Scan(
			&f.Timestamp, &f.FlowHash, &f.SrcMAC, &f.DstMAC, &f.EtherType, &f.InnerEtherType,
			&f.L2Proto, &f.VlanID, &f.VlanDepth, &bcast, &mcast, &hasL3,
			&f.L3Proto, &f.Icmpv6Type, &f.Ipv6ExtMask, &srcIP, &dstIP, &f.FiveTuple.SrcPort, &f.FiveTuple.DstPort,
			&f.FiveTuple.Protocol, &f.PacketCount, &f.BytesCount, &f.SessionType, &f.Media,
		); err != nil {
			return nil, 0, fmt.Errorf("l2_frames scan: %w", err)
		}
		f.IsBroadcast = bcast != 0
		f.IsMulticast = mcast != 0
		f.HasL3 = hasL3 != 0
		f.FiveTuple.SrcIP = srcIP
		f.FiveTuple.DstIP = dstIP
		out = append(out, &f)
	}
	return out, total, rows.Err()
}

// ───── L2 aggregate stats (time-windowed KPIs + charts) ───────────────────

// L2ProtoCount is one slice of the L2-protocol distribution.
type L2ProtoCount struct {
	Proto int    `json:"proto"`
	Count uint64 `json:"count"`
}

// L2MacCount is one MAC's frame count (src+dst combined).
type L2MacCount struct {
	Mac   string `json:"mac"`
	Count uint64 `json:"count"`
}

// L2MediaCount is one link-medium's frame count (ethernet/wifi/cellular/...).
type L2MediaCount struct {
	Media string `json:"media"`
	Count uint64 `json:"count"`
}

// L2Stats are link-layer KPIs + chart series aggregated over [Since, Until).
type L2Stats struct {
	Total      uint64         `json:"total"`
	Broadcast  uint64         `json:"broadcast"`
	Multicast  uint64         `json:"multicast"`
	Vlan       uint64         `json:"vlan"`
	Arp        uint64         `json:"arp"`
	UniqueVlan uint64         `json:"unique_vlan"`
	UniqueMac  uint64         `json:"unique_mac"`
	ProtoDist  []L2ProtoCount `json:"proto_dist"`
	TopMacs    []L2MacCount   `json:"top_macs"`
	MediaDist  []L2MediaCount `json:"media_dist"`
}

// QueryL2Stats aggregates link-layer KPIs and chart series over the time
// window described by `q` (Since/Until/Search honoured; pagination ignored).
// Powers the Link-Layer view's KPI cards and the two charts when scoped to a
// historical range.
func (c *ClickHouse) QueryL2Stats(ctx context.Context, q L2Query) (*L2Stats, error) {
	q.applyDefaults()
	where, args := l2Where(c.cfg, q)

	out := &L2Stats{ProtoDist: []L2ProtoCount{}, TopMacs: []L2MacCount{}, MediaDist: []L2MediaCount{}}

	// 1) Scalar KPIs in a single scan.
	if err := c.conn.QueryRow(ctx,
		"SELECT count(), "+
			"countIf(is_broadcast = 1), countIf(is_multicast = 1), "+
			"countIf(vlan_id > 0), countIf(l2_proto IN (1, 2)), "+
			"uniqExactIf(vlan_id, vlan_id > 0) "+
			"FROM netsentry.l2_frames "+where,
		args...,
	).Scan(&out.Total, &out.Broadcast, &out.Multicast, &out.Vlan, &out.Arp, &out.UniqueVlan); err != nil {
		return nil, fmt.Errorf("l2_stats kpis: %w", err)
	}

	// 2) Unique MAC across src+dst (separate scan: arrayJoin would skew #1).
	macUnion := "SELECT src_mac AS mac FROM netsentry.l2_frames " + where +
		" UNION ALL SELECT dst_mac AS mac FROM netsentry.l2_frames " + where
	macArgs := append(append([]any{}, args...), args...)
	if err := c.conn.QueryRow(ctx,
		"SELECT uniqExact(mac) FROM ("+macUnion+") WHERE mac != ''", macArgs...,
	).Scan(&out.UniqueMac); err != nil {
		return nil, fmt.Errorf("l2_stats uniq_mac: %w", err)
	}

	// 3) L2 protocol distribution (pie).
	protoRows, err := c.conn.Query(ctx,
		"SELECT l2_proto, count() AS c FROM netsentry.l2_frames "+where+
			" GROUP BY l2_proto ORDER BY c DESC", args...,
	)
	if err != nil {
		return nil, fmt.Errorf("l2_stats proto_dist: %w", err)
	}
	for protoRows.Next() {
		var p uint8
		var cnt uint64
		if err := protoRows.Scan(&p, &cnt); err != nil {
			protoRows.Close()
			return nil, fmt.Errorf("l2_stats proto_dist scan: %w", err)
		}
		out.ProtoDist = append(out.ProtoDist, L2ProtoCount{Proto: int(p), Count: cnt})
	}
	protoRows.Close()
	if err := protoRows.Err(); err != nil {
		return nil, err
	}

	// 4) Top MACs (src+dst combined) bar.
	macRows, err := c.conn.Query(ctx,
		"SELECT mac, count() AS c FROM ("+macUnion+") WHERE mac != '' "+
			"GROUP BY mac ORDER BY c DESC LIMIT 10", macArgs...,
	)
	if err != nil {
		return nil, fmt.Errorf("l2_stats top_macs: %w", err)
	}
	for macRows.Next() {
		var mac string
		var cnt uint64
		if err := macRows.Scan(&mac, &cnt); err != nil {
			macRows.Close()
			return nil, fmt.Errorf("l2_stats top_macs scan: %w", err)
		}
		out.TopMacs = append(out.TopMacs, L2MacCount{Mac: mac, Count: cnt})
	}
	macRows.Close()
	if err := macRows.Err(); err != nil {
		return nil, err
	}

	// 5) Link-medium distribution (ethernet/wifi/cellular/...).
	mediaRows, err := c.conn.Query(ctx,
		"SELECT media, count() AS c FROM netsentry.l2_frames "+where+
			" GROUP BY media ORDER BY c DESC", args...,
	)
	if err != nil {
		return nil, fmt.Errorf("l2_stats media_dist: %w", err)
	}
	for mediaRows.Next() {
		var m string
		var cnt uint64
		if err := mediaRows.Scan(&m, &cnt); err != nil {
			mediaRows.Close()
			return nil, fmt.Errorf("l2_stats media_dist scan: %w", err)
		}
		if m == "" {
			m = "unknown"
		}
		out.MediaDist = append(out.MediaDist, L2MediaCount{Media: m, Count: cnt})
	}
	mediaRows.Close()
	if err := mediaRows.Err(); err != nil {
		return nil, err
	}

	return out, nil
}

// ───── L2 time-series (trend) ─────────────────────────────────────────────

// L2Bucket is one time bucket of the link-layer trend series. Used to spot
// anomalies (ARP storms, broadcast spikes) over a historical window.
type L2Bucket struct {
	Ts        string `json:"ts"` // RFC3339 (bucket start)
	Frames    uint64 `json:"frames"`
	Bytes     uint64 `json:"bytes"`
	Broadcast uint64 `json:"broadcast"`
	Multicast uint64 `json:"multicast"`
	Arp       uint64 `json:"arp"`
}

// QueryL2Timeseries returns a time-bucketed link-layer trend over the window
// in `q`. bucketSec is the bucket width in seconds; when <= 0 it is derived
// from the range to yield ~60 buckets (clamped to [1s, 1d]). All l2Where
// filters (media/proto/mac/search) apply, so it also powers the per-address
// trend in the drilldown drawer.
func (c *ClickHouse) QueryL2Timeseries(ctx context.Context, q L2Query, bucketSec int) ([]L2Bucket, error) {
	q.applyDefaults()
	until := q.Until
	if until.IsZero() {
		until = time.Now()
	}
	if bucketSec <= 0 {
		span := until.Sub(q.Since)
		if span <= 0 {
			span = time.Hour
		}
		bucketSec = int(span.Seconds()) / 60
		if bucketSec < 1 {
			bucketSec = 1
		}
		if bucketSec > 86400 {
			bucketSec = 86400
		}
	}
	where, args := l2Where(c.cfg, q)
	qstr := fmt.Sprintf(
		"SELECT toStartOfInterval(timestamp, INTERVAL %d second) AS b, "+
			"count(), sum(bytes_count), countIf(is_broadcast = 1), "+
			"countIf(is_multicast = 1), countIf(l2_proto IN (1, 2)) "+
			"FROM netsentry.l2_frames %s GROUP BY b ORDER BY b",
		bucketSec, where,
	)
	rows, err := c.conn.Query(ctx, qstr, args...)
	if err != nil {
		return nil, fmt.Errorf("l2_timeseries: %w", err)
	}
	defer rows.Close()

	out := make([]L2Bucket, 0, 64)
	for rows.Next() {
		var (
			ts time.Time
			b  L2Bucket
		)
		if err := rows.Scan(&ts, &b.Frames, &b.Bytes, &b.Broadcast, &b.Multicast, &b.Arp); err != nil {
			return nil, fmt.Errorf("l2_timeseries scan: %w", err)
		}
		b.Ts = ts.Format(time.RFC3339)
		out = append(out, b)
	}
	return out, rows.Err()
}

// ───── L2 conversations (endpoint pairing) ────────────────────────────────

// L2Conversation is one unordered MAC-pair endpoint conversation. This is the
// feasible link-layer "pairing" view; true ARP request/reply transaction
// pairing requires capture-side ARP opcode/sender-target parsing not yet
// exported by the probe.
type L2Conversation struct {
	MacA   string `json:"mac_a"`
	MacB   string `json:"mac_b"`
	Frames uint64 `json:"frames"`
	Bytes  uint64 `json:"bytes"`
	LastTs string `json:"last_ts"` // RFC3339 of the most recent frame
}

// QueryL2Conversations groups frames into unordered MAC-pair conversations
// (A<->B), ordered by frame count. Honours all l2Where filters. `limit`
// defaults to 50 (capped at 500).
func (c *ClickHouse) QueryL2Conversations(ctx context.Context, q L2Query, limit int) ([]L2Conversation, error) {
	q.applyDefaults()
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	where, args := l2Where(c.cfg, q)
	where += " AND src_mac != '' AND dst_mac != ''"
	qstr := "SELECT least(src_mac, dst_mac) AS a, greatest(src_mac, dst_mac) AS b, " +
		"count() AS c, sum(bytes_count), max(timestamp) " +
		"FROM netsentry.l2_frames " + where +
		" GROUP BY a, b ORDER BY c DESC LIMIT ?"
	args = append(args, limit)

	rows, err := c.conn.Query(ctx, qstr, args...)
	if err != nil {
		return nil, fmt.Errorf("l2_conversations: %w", err)
	}
	defer rows.Close()

	out := make([]L2Conversation, 0, limit)
	for rows.Next() {
		var (
			cv L2Conversation
			ts time.Time
		)
		if err := rows.Scan(&cv.MacA, &cv.MacB, &cv.Frames, &cv.Bytes, &ts); err != nil {
			return nil, fmt.Errorf("l2_conversations scan: %w", err)
		}
		cv.LastTs = ts.Format(time.RFC3339)
		out = append(out, cv)
	}
	return out, rows.Err()
}

// ───── Insights aggregation ──────────────────────────────────────────────

// Insights summarises both transaction tables over a rolling window. Used
// by the Overview dashboard cards. All percentile/avg fields are 0 when
// there are no paired rows.
type Insights struct {
	WindowSeconds int    `json:"window_s"`
	GeneratedAt   string `json:"generated_at"` // RFC3339 string

	DNS  ProtoInsight `json:"dns"`
	HTTP ProtoInsight `json:"http"`

	TopSlowDomains []SlowEntry  `json:"top_slow_domains"` // DNS, paired only
	TopSlowHosts   []SlowEntry  `json:"top_slow_hosts"`   // HTTP, paired only
	TopErrorHosts  []ErrorEntry `json:"top_error_hosts"`  // HTTP 4xx/5xx hosts
}

// ProtoInsight is the per-protocol latency + error summary.
type ProtoInsight struct {
	Total     uint64  `json:"total"`
	Paired    uint64  `json:"paired"`
	Timeouts  uint64  `json:"timeouts"`
	Errors    uint64  `json:"errors"` // NXDOMAIN/SERVFAIL for DNS, 4xx/5xx for HTTP
	ErrorRate float64 `json:"error_rate"`
	P50       float64 `json:"p50_ms"`
	P95       float64 `json:"p95_ms"`
	P99       float64 `json:"p99_ms"`
	Avg       float64 `json:"avg_ms"`
}

// SlowEntry is one row of "top slow" leaderboard.
type SlowEntry struct {
	Key   string  `json:"key"` // domain or host
	P95   float64 `json:"p95_ms"`
	Count uint64  `json:"count"`
}

// ErrorEntry is one row of "top error hosts" leaderboard.
type ErrorEntry struct {
	Host      string  `json:"host"`
	Errors    uint64  `json:"errors"`
	Total     uint64  `json:"total"`
	ErrorRate float64 `json:"error_rate"`
	WorstCode uint16  `json:"worst_code"`
}

// TxInsights computes the dashboard summary over the last `window`. ~5
// small queries; total round-trip is <50 ms on a localhost CH for the
// 24h window typical of M1.
func (c *ClickHouse) TxInsights(ctx context.Context, window time.Duration) (*Insights, error) {
	if window <= 0 {
		window = 5 * time.Minute
	}
	now := time.Now()
	since := now.Add(-window)
	tID, pID := c.cfg.TenantID, c.cfg.ProbeID

	out := &Insights{
		WindowSeconds: int(window.Seconds()),
		GeneratedAt:   now.UTC().Format(time.RFC3339),
	}

	// ── DNS summary ────────────────────────────────────────────────────
	if err := c.conn.QueryRow(ctx,
		`SELECT
		   count() AS total,
		   countIf(timeout = 0) AS paired,
		   countIf(timeout = 1) AS tmo,
		   countIf(timeout = 0 AND rcode != 0) AS errs,
		   coalesce(quantileIf(0.50)(latency_ms, timeout = 0), 0),
		   coalesce(quantileIf(0.95)(latency_ms, timeout = 0), 0),
		   coalesce(quantileIf(0.99)(latency_ms, timeout = 0), 0),
		   coalesce(avgIf(latency_ms, timeout = 0), 0)
		 FROM netsentry.dns_transactions
		 WHERE tenant_id = ? AND probe_id = ? AND query_ts >= ?`,
		tID, pID, since,
	).Scan(
		&out.DNS.Total, &out.DNS.Paired, &out.DNS.Timeouts, &out.DNS.Errors,
		&out.DNS.P50, &out.DNS.P95, &out.DNS.P99, &out.DNS.Avg,
	); err != nil {
		return nil, fmt.Errorf("insights dns summary: %w", err)
	}
	if out.DNS.Total > 0 {
		out.DNS.ErrorRate = float64(out.DNS.Errors+out.DNS.Timeouts) / float64(out.DNS.Total)
	}

	// ── HTTP summary ───────────────────────────────────────────────────
	if err := c.conn.QueryRow(ctx,
		`SELECT
		   count() AS total,
		   countIf(timeout = 0) AS paired,
		   countIf(timeout = 1) AS tmo,
		   countIf(timeout = 0 AND status_code >= 400) AS errs,
		   coalesce(quantileIf(0.50)(latency_ms, timeout = 0), 0),
		   coalesce(quantileIf(0.95)(latency_ms, timeout = 0), 0),
		   coalesce(quantileIf(0.99)(latency_ms, timeout = 0), 0),
		   coalesce(avgIf(latency_ms, timeout = 0), 0)
		 FROM netsentry.http_transactions
		 WHERE tenant_id = ? AND probe_id = ? AND request_ts >= ?`,
		tID, pID, since,
	).Scan(
		&out.HTTP.Total, &out.HTTP.Paired, &out.HTTP.Timeouts, &out.HTTP.Errors,
		&out.HTTP.P50, &out.HTTP.P95, &out.HTTP.P99, &out.HTTP.Avg,
	); err != nil {
		return nil, fmt.Errorf("insights http summary: %w", err)
	}
	if out.HTTP.Total > 0 {
		out.HTTP.ErrorRate = float64(out.HTTP.Errors+out.HTTP.Timeouts) / float64(out.HTTP.Total)
	}

	// ── slowest domains (DNS) ──────────────────────────────────────────
	if rows, err := c.conn.Query(ctx,
		`SELECT domain, quantile(0.95)(latency_ms) AS p95, count() AS cnt
		 FROM netsentry.dns_transactions
		 WHERE tenant_id = ? AND probe_id = ? AND query_ts >= ?
		   AND timeout = 0 AND domain != ''
		 GROUP BY domain HAVING cnt >= 2
		 ORDER BY p95 DESC LIMIT 10`,
		tID, pID, since,
	); err == nil {
		defer rows.Close()
		for rows.Next() {
			var e SlowEntry
			if err := rows.Scan(&e.Key, &e.P95, &e.Count); err == nil {
				out.TopSlowDomains = append(out.TopSlowDomains, e)
			}
		}
	}

	// ── slowest hosts (HTTP) ───────────────────────────────────────────
	if rows, err := c.conn.Query(ctx,
		`SELECT host, quantile(0.95)(latency_ms) AS p95, count() AS cnt
		 FROM netsentry.http_transactions
		 WHERE tenant_id = ? AND probe_id = ? AND request_ts >= ?
		   AND timeout = 0 AND host != ''
		 GROUP BY host HAVING cnt >= 2
		 ORDER BY p95 DESC LIMIT 10`,
		tID, pID, since,
	); err == nil {
		defer rows.Close()
		for rows.Next() {
			var e SlowEntry
			if err := rows.Scan(&e.Key, &e.P95, &e.Count); err == nil {
				out.TopSlowHosts = append(out.TopSlowHosts, e)
			}
		}
	}

	// ── error hosts (HTTP 4xx/5xx) ─────────────────────────────────────
	if rows, err := c.conn.Query(ctx,
		`SELECT host,
		        countIf(status_code >= 400) AS errs,
		        count() AS total,
		        max(if(status_code >= 400, status_code, toUInt16(0))) AS worst
		 FROM netsentry.http_transactions
		 WHERE tenant_id = ? AND probe_id = ? AND request_ts >= ?
		   AND timeout = 0 AND host != ''
		 GROUP BY host HAVING errs > 0
		 ORDER BY errs DESC, total DESC LIMIT 10`,
		tID, pID, since,
	); err == nil {
		defer rows.Close()
		for rows.Next() {
			var e ErrorEntry
			if err := rows.Scan(&e.Host, &e.Errors, &e.Total, &e.WorstCode); err == nil {
				if e.Total > 0 {
					e.ErrorRate = float64(e.Errors) / float64(e.Total)
				}
				out.TopErrorHosts = append(out.TopErrorHosts, e)
			}
		}
	}
	return out, nil
}

// OverviewStats aggregates network/transport/application layer counts
// from session_flows over a time window. Used by the dashboard overview page.
type OverviewStats struct {
	WindowSeconds int     `json:"window_seconds"`
	GeneratedAt   string  `json:"generated_at"`
	UniqueSrcIPs  uint64  `json:"unique_src_ips"`
	UniqueDstIPs  uint64  `json:"unique_dst_ips"`
	IPv4Flows     uint64  `json:"ipv4_flows"`
	IPv6Flows     uint64  `json:"ipv6_flows"`
	TCPFlows      uint64  `json:"tcp_flows"`
	UDPFlows      uint64  `json:"udp_flows"`
	OtherL4Flows  uint64  `json:"other_l4_flows"`
	UniqueDstPort uint64  `json:"unique_dst_ports"`
	TotalFlows    uint64  `json:"total_flows"`
	ClassifiedPct float64 `json:"classified_pct"`
}

// QueryOverviewStats queries ClickHouse for network/transport/app layer
// aggregate stats over the last `window`.
func (c *ClickHouse) QueryOverviewStats(ctx context.Context, window time.Duration) (*OverviewStats, error) {
	if window <= 0 {
		window = 1 * time.Hour
	}
	now := time.Now()
	since := now.Add(-window)
	tID, pID := c.cfg.TenantID, c.cfg.ProbeID

	out := &OverviewStats{
		WindowSeconds: int(window.Seconds()),
		GeneratedAt:   now.UTC().Format(time.RFC3339),
	}

	var classified uint64
	if err := c.conn.QueryRow(ctx,
		`SELECT
		   uniqExact(src_ip)   AS usrc,
		   uniqExact(dst_ip)   AS udst,
		   countIf(position(src_ip, ':') = 0) AS ipv4,
		   countIf(position(src_ip, ':') > 0) AS ipv6,
		   countIf(protocol = 'TCP')     AS tcp,
		   countIf(protocol = 'UDP')     AS udp,
		   countIf(protocol != 'TCP' AND protocol != 'UDP') AS other_l4,
		   uniqExact(dst_port)           AS uport,
		   count()                       AS total,
		   countIf(app_proto != '')      AS classified
		 FROM netsentry.session_flows
		 WHERE tenant_id = ? AND probe_id = ? AND timestamp >= ?`,
		tID, pID, since,
	).Scan(
		&out.UniqueSrcIPs, &out.UniqueDstIPs,
		&out.IPv4Flows, &out.IPv6Flows,
		&out.TCPFlows, &out.UDPFlows, &out.OtherL4Flows,
		&out.UniqueDstPort,
		&out.TotalFlows, &classified,
	); err != nil {
		return out, fmt.Errorf("overview stats: %w", err)
	}
	if out.TotalFlows > 0 {
		out.ClassifiedPct = float64(classified) / float64(out.TotalFlows) * 100
	}
	return out, nil
}
