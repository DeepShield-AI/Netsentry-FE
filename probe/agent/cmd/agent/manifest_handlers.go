package main

// manifest_handlers.go — PCAP segment manifest and session index API.
//
// These endpoints power the Session-based PCAP indexing system:
//
//   - GET /pcap/manifest      → list all tracked segments with time ranges
//   - GET /pcap/session-index → query session_flows for discoverable sessions,
//                                with segment coverage from the manifest

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"netsentry/probe/agent/internal/manifest"
	"netsentry/probe/agent/internal/store"
)

// pcapManifestHandler returns the segment manifest: all tracked segments with
// their time ranges, sizes, and packet counts. Supports time filtering via
// ?since= and ?until= (RFC3339 or unix seconds).
func pcapManifestHandler(m manifest.ManifestStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if m == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": "manifest not available (pcap dir not configured)",
			})
			return
		}

		since, ok1 := parseTimeParam(r.URL.Query().Get("since"))
		until, ok2 := parseTimeParam(r.URL.Query().Get("until"))
		if !ok1 || !ok2 {
			http.Error(w, "invalid since/until", http.StatusBadRequest)
			return
		}

		var sinceNs, untilNs int64
		if !since.IsZero() {
			sinceNs = since.UnixNano()
		}
		if !until.IsZero() {
			untilNs = until.UnixNano()
		}

		var segs []*manifest.Segment
		if sinceNs > 0 || untilNs > 0 {
			segs = m.SegmentsInRange(sinceNs, untilNs)
		} else {
			segs = m.All()
		}

		type segJSON struct {
			ID           uint32 `json:"id"`
			Name         string `json:"name"`
			WorkerID     int    `json:"worker_id"`
			TsStart      string `json:"ts_start"`
			TsEnd        string `json:"ts_end"`
			Bytes        int64  `json:"bytes"`
			Packets      uint64 `json:"packets"`
			SealedAt     string `json:"sealed_at"`
			Compressed   int    `json:"compressed"`
			IdxBytes     int    `json:"idx_bytes"`
			UniqueFlows  int    `json:"unique_flows"`
			FlowfeatDone int    `json:"flowfeat_done"`
			ZeekDone     int    `json:"zeek_done"`
		}
		items := make([]segJSON, 0, len(segs))
		for _, s := range segs {
			items = append(items, segJSON{
				ID:           s.ID,
				Name:         s.Name,
				WorkerID:     s.WorkerID,
				TsStart:      s.StartTime().UTC().Format(time.RFC3339Nano),
				TsEnd:        s.EndTime().UTC().Format(time.RFC3339Nano),
				Bytes:        s.Bytes,
				Packets:      s.Packets,
				SealedAt:     time.Unix(s.SealedAt, 0).UTC().Format(time.RFC3339),
				Compressed:   s.Compressed,
				IdxBytes:     s.IdxBytes,
				UniqueFlows:  s.UniqueFlows,
				FlowfeatDone: s.FlowfeatDone,
				ZeekDone:     s.ZeekDone,
			})
		}

		// Summary stats.
		var totalBytes int64
		var totalPackets uint64
		for _, s := range segs {
			totalBytes += s.Bytes
			totalPackets += s.Packets
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"count":         len(items),
			"total_bytes":   totalBytes,
			"total_packets": totalPackets,
			"segments":      items,
		})
	}
}

// pcapSessionIndexHandler queries session_flows (ClickHouse) to find sessions
// matching the given filters, then enriches results with segment coverage from
// the manifest. This is the "discovery" API: analyst finds sessions of interest
// and then uses /pcap/session to extract the actual packets.
//
// Query params:
//
//	ip        (optional) match src_ip or dst_ip
//	src_ip    (optional) match src_ip only
//	dst_ip    (optional) match dst_ip only
//	port      (optional) match src_port or dst_port
//	proto     (optional) TCP/UDP/ICMP or number
//	service   (optional) session_type: DNS/HTTP/TLS/ICMP/Other
//	host      (optional) host_server_name contains (SNI/domain/HTTP host)
//	since     (optional) RFC3339 or unix-seconds lower bound
//	until     (optional) RFC3339 or unix-seconds upper bound
//	limit     (optional) max results, default 100
func pcapSessionIndexHandler(ch *store.ClickHouse, m manifest.ManifestStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ch == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"disabled": true,
				"error":    "ClickHouse not available",
			})
			return
		}

		q := r.URL.Query()
		since, ok1 := parseTimeParam(q.Get("since"))
		until, ok2 := parseTimeParam(q.Get("until"))
		if !ok1 || !ok2 {
			http.Error(w, "invalid since/until", http.StatusBadRequest)
			return
		}

		limit := 100
		if v := q.Get("limit"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 1000 {
				limit = n
			}
		}

		// Build the ClickHouse query.
		params := sessionIndexParams{
			IP:      strings.TrimSpace(q.Get("ip")),
			SrcIP:   strings.TrimSpace(q.Get("src_ip")),
			DstIP:   strings.TrimSpace(q.Get("dst_ip")),
			Port:    q.Get("port"),
			Proto:   strings.TrimSpace(q.Get("proto")),
			Service: strings.TrimSpace(q.Get("service")),
			Host:    strings.TrimSpace(q.Get("host")),
			Since:   since,
			Until:   until,
			Limit:   limit,
		}

		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()

		sessions, err := querySessionIndex(ctx, ch, params)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}

		// Enrich with segment coverage from manifest.
		if m != nil {
			for _, sess := range sessions {
				segs := m.SegmentsInRange(sess.FirstPktNs, sess.LastPktNs)
				sess.SegmentCount = len(segs)
				for _, seg := range segs {
					sess.SegmentIDs = append(sess.SegmentIDs, seg.ID)
				}
			}
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"count":    len(sessions),
			"sessions": sessions,
		})
	}
}

// sessionIndexParams holds the parsed query parameters.
type sessionIndexParams struct {
	IP      string
	SrcIP   string
	DstIP   string
	Port    string
	Proto   string
	Service string
	Host    string
	Since   time.Time
	Until   time.Time
	Limit   int
}

// sessionIndexResult is one discovered session.
type sessionIndexResult struct {
	FlowHash   uint64 `json:"flow_hash"`
	SrcIP      string `json:"src_ip"`
	DstIP      string `json:"dst_ip"`
	SrcPort    uint16 `json:"src_port"`
	DstPort    uint16 `json:"dst_port"`
	Proto      string `json:"proto"`
	Service    string `json:"service"`
	Host       string `json:"host,omitempty"`
	FirstPktTs string `json:"first_pkt_ts"`
	LastPktTs  string `json:"last_pkt_ts"`
	FirstPktNs int64  `json:"-"` // internal for manifest lookup
	LastPktNs  int64  `json:"-"`
	Packets    uint64 `json:"packets"`
	Bytes      uint64 `json:"bytes"`
	DurationMs uint32 `json:"duration_ms"`
	AppProto   string `json:"app_proto,omitempty"`
	Category   string `json:"category,omitempty"`
	Direction  string `json:"direction,omitempty"`
	// Segment coverage (enriched from manifest).
	SegmentCount int      `json:"segment_count"`
	SegmentIDs   []uint32 `json:"segment_ids,omitempty"`
}

// querySessionIndex runs an aggregation query against session_flows to find
// distinct sessions (grouped by flow_hash) matching the filters.
func querySessionIndex(ctx context.Context, ch *store.ClickHouse, p sessionIndexParams) ([]*sessionIndexResult, error) {
	// Build WHERE clauses.
	var clauses []string
	var args []any

	if p.IP != "" {
		clauses = append(clauses, "(src_ip = toIPv6(?) OR dst_ip = toIPv6(?))")
		args = append(args, p.IP, p.IP)
	}
	if p.SrcIP != "" {
		clauses = append(clauses, "src_ip = toIPv6(?)")
		args = append(args, p.SrcIP)
	}
	if p.DstIP != "" {
		clauses = append(clauses, "dst_ip = toIPv6(?)")
		args = append(args, p.DstIP)
	}
	if p.Port != "" {
		if n, err := strconv.Atoi(p.Port); err == nil {
			clauses = append(clauses, "(src_port = ? OR dst_port = ?)")
			args = append(args, uint16(n), uint16(n))
		}
	}
	if p.Proto != "" {
		clauses = append(clauses, "protocol = ?")
		args = append(args, strings.ToUpper(p.Proto))
	}
	if p.Service != "" {
		clauses = append(clauses, "session_type = ?")
		args = append(args, p.Service)
	}
	if p.Host != "" {
		clauses = append(clauses, "host_server_name LIKE ?")
		args = append(args, "%"+p.Host+"%")
	}
	if !p.Since.IsZero() {
		clauses = append(clauses, "timestamp >= ?")
		args = append(args, p.Since)
	}
	if !p.Until.IsZero() {
		clauses = append(clauses, "timestamp < ?")
		args = append(args, p.Until)
	}

	where := ""
	if len(clauses) > 0 {
		where = "WHERE " + strings.Join(clauses, " AND ")
	}

	query := `
		SELECT
			flow_hash,
			any(src_ip) AS src_ip,
			any(dst_ip) AS dst_ip,
			any(src_port) AS src_port,
			any(dst_port) AS dst_port,
			any(protocol) AS protocol,
			any(session_type) AS session_type,
			any(host_server_name) AS host_server_name,
			min(timestamp) AS first_pkt_ts,
			max(timestamp) AS last_pkt_ts,
			sum(packet_count) AS packets,
			sum(bytes_count) AS bytes,
			max(duration_ms) AS duration_ms,
			any(app_proto) AS app_proto,
			any(category) AS category,
			any(direction) AS direction
		FROM netsentry.session_flows
		` + where + `
		GROUP BY flow_hash
		ORDER BY first_pkt_ts DESC
		LIMIT ?
	`
	args = append(args, p.Limit)

	rows, err := ch.Conn().Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []*sessionIndexResult
	for rows.Next() {
		var r sessionIndexResult
		var srcIP, dstIP net.IP
		var firstTs, lastTs time.Time
		if err := rows.Scan(
			&r.FlowHash,
			&srcIP, &dstIP,
			&r.SrcPort, &r.DstPort,
			&r.Proto,
			&r.Service,
			&r.Host,
			&firstTs, &lastTs,
			&r.Packets, &r.Bytes,
			&r.DurationMs,
			&r.AppProto,
			&r.Category,
			&r.Direction,
		); err != nil {
			return results, err
		}
		r.SrcIP = srcIP.String()
		r.DstIP = dstIP.String()
		r.FirstPktTs = firstTs.UTC().Format(time.RFC3339Nano)
		r.LastPktTs = lastTs.UTC().Format(time.RFC3339Nano)
		r.FirstPktNs = firstTs.UnixNano()
		r.LastPktNs = lastTs.UnixNano()
		results = append(results, &r)
	}
	return results, nil
}
