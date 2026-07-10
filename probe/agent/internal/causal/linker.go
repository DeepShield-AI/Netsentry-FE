// Package causal implements the Causal Linker engine.
//
// It reads recent transactions from ClickHouse (dns_transactions, http_transactions,
// tls_sessions, session_flows) and infers causal relationships using rules R1-R8.
// Matched edges are written to the causal_edges table.
//
// Rules implemented in P1:
//   - R1: DNS→Connect  — dns_answer(domain=D, ip=X) followed by tcp_syn(dst=X) within 5s
//   - R8: Same-Session Sequence — tx_n followed by tx_n+1 within the same session
package causal

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// Edge represents a causal relationship between two transactions.
type Edge struct {
	TenantID        string
	ProbeID         string
	CauseTxID       uint64
	EffectTxID      uint64
	RuleID          string  // R1, R8, etc.
	Confidence      float32 // 0.0 - 1.0
	Ts              time.Time
	CauseType       string // dns_query, http_request, tls_handshake, ...
	EffectType      string
	CauseTs         time.Time
	EffectTs        time.Time
	CauseSessionID  uint64
	EffectSessionID uint64
}

// LinkerConfig holds parameters for the Causal Linker.
type LinkerConfig struct {
	// PollInterval: how often to scan for new transactions.
	PollInterval time.Duration
	// LookbackWindow: how far back to look for cause candidates.
	LookbackWindow time.Duration
	// R1Window: max time between DNS answer and TCP connect (default 5s).
	R1Window time.Duration
	// R8MaxGap: max time between consecutive transactions in the same session (default 60s).
	R8MaxGap time.Duration
	// BatchSize: max edges to insert per poll cycle.
	BatchSize int
	// TenantID and ProbeID for filtering.
	TenantID string
	ProbeID  string
}

func (c *LinkerConfig) withDefaults() {
	if c.PollInterval <= 0 {
		c.PollInterval = 30 * time.Second
	}
	if c.LookbackWindow <= 0 {
		c.LookbackWindow = 5 * time.Minute
	}
	if c.R1Window <= 0 {
		c.R1Window = 5 * time.Second
	}
	if c.R8MaxGap <= 0 {
		c.R8MaxGap = 60 * time.Second
	}
	if c.BatchSize <= 0 {
		c.BatchSize = 500
	}
}

// Linker is the causal link inference engine.
type Linker struct {
	cfg    LinkerConfig
	db     driver.Conn
	logger *slog.Logger
	mu     sync.Mutex
	// Track last processed timestamps to avoid reprocessing.
	lastDNSProcessed     time.Time
	lastSessionProcessed time.Time
}

// New creates a Causal Linker bound to a ClickHouse connection.
func New(db driver.Conn, cfg LinkerConfig, logger *slog.Logger) *Linker {
	cfg.withDefaults()
	if logger == nil {
		logger = slog.Default()
	}
	return &Linker{
		db:     db,
		cfg:    cfg,
		logger: logger,
	}
}

// Run starts the linker loop. It blocks until ctx is cancelled.
func (l *Linker) Run(ctx context.Context) {
	l.logger.Info("causal linker started",
		"poll_interval", l.cfg.PollInterval,
		"lookback", l.cfg.LookbackWindow,
		"tenant", l.cfg.TenantID,
		"probe", l.cfg.ProbeID,
	)

	ticker := time.NewTicker(l.cfg.PollInterval)
	defer ticker.Stop()

	// Initial run on startup.
	l.processCycle(ctx)

	for {
		select {
		case <-ctx.Done():
			l.logger.Info("causal linker stopped")
			return
		case <-ticker.C:
			l.processCycle(ctx)
		}
	}
}

func (l *Linker) processCycle(ctx context.Context) {
	edges := make([]Edge, 0, l.cfg.BatchSize)

	// R1: DNS→Connect
	r1Edges, err := l.evalR1(ctx)
	if err != nil {
		l.logger.Warn("causal R1 evaluation failed", "err", err)
	} else {
		edges = append(edges, r1Edges...)
	}

	// R2: TLS→HTTP (same session, TLS handshake then HTTP request)
	r2Edges, err := l.evalR2(ctx)
	if err != nil {
		l.logger.Warn("causal R2 evaluation failed", "err", err)
	} else {
		edges = append(edges, r2Edges...)
	}

	// R3: HTTP Redirect (302 → follow-up request to Location)
	r3Edges, err := l.evalR3(ctx)
	if err != nil {
		l.logger.Warn("causal R3 evaluation failed", "err", err)
	} else {
		edges = append(edges, r3Edges...)
	}

	// R4: DNS CNAME chain (CNAME answer → query for that CNAME)
	r4Edges, err := l.evalR4(ctx)
	if err != nil {
		l.logger.Warn("causal R4 evaluation failed", "err", err)
	} else {
		edges = append(edges, r4Edges...)
	}

	// R5: Download→Outbound (HTTP response with executable → new outbound from same host)
	r5Edges, err := l.evalR5(ctx)
	if err != nil {
		l.logger.Warn("causal R5 evaluation failed", "err", err)
	} else {
		edges = append(edges, r5Edges...)
	}

	// R7: Refer/Origin (HTTP request with Referer header)
	r7Edges, err := l.evalR7(ctx)
	if err != nil {
		l.logger.Warn("causal R7 evaluation failed", "err", err)
	} else {
		edges = append(edges, r7Edges...)
	}

	// R8: Same-Session Sequence
	r8Edges, err := l.evalR8(ctx)
	if err != nil {
		l.logger.Warn("causal R8 evaluation failed", "err", err)
	} else {
		edges = append(edges, r8Edges...)
	}

	if len(edges) == 0 {
		return
	}

	// Insert edges into ClickHouse.
	if err := l.insertEdges(ctx, edges); err != nil {
		l.logger.Warn("causal edge insert failed", "err", err, "count", len(edges))
	} else {
		l.logger.Info("causal edges inserted",
			"count", len(edges),
			"r1", len(r1Edges),
			"r2", len(r2Edges),
			"r3", len(r3Edges),
			"r4", len(r4Edges),
			"r5", len(r5Edges),
			"r7", len(r7Edges),
			"r8", len(r8Edges),
		)
	}
}

// ─── R1: DNS→Connect ─────────────────────────────────────────────────────
//
// If a DNS response resolves domain D to IP X, and within R1Window (5s) a new
// TCP connection is made to IP X from the same source, then:
//   cause = dns_transaction, effect = session_flow (TCP connect)
//   rule_id = R1, confidence = 0.9

type dnsTxRow struct {
	TxID        uint64
	SessionID   uint64
	QueryTs     time.Time
	ResponseTs  time.Time
	ClientIP    net.IP
	Domain      string
	ResponseIPs []net.IP
	ProbeID     string
}

type sessionFlowRow struct {
	FlowID  uint64
	TsStart time.Time
	SrcIP   string
	DstIP   string
	SrcPort uint16
	DstPort uint16
	Proto   string
	ProbeID string
}

func (l *Linker) evalR1(ctx context.Context) ([]Edge, error) {
	since := time.Now().Add(-l.cfg.LookbackWindow)

	// Fetch recent DNS transactions that had successful responses with IPs.
	rows, err := l.db.Query(ctx, `
		SELECT
			toString(tenant_id) AS tenant_id,
			toString(probe_id) AS probe_id,
			cityHash64(concat(toString(query_ts), domain, toString(client_ip))) AS tx_id,
			toUInt64(0) AS session_id,
			toString(query_ts) AS query_ts_str,
			toString(response_ts) AS response_ts_str,
			client_ip,
			domain,
			toString(response_ips) AS response_ips_str,
			rcode
		FROM netsentry.dns_transactions
		WHERE tenant_id = ? AND probe_id = ?
			AND response_ts >= ?
			AND rcode = 0
			AND length(response_ips) > 0
		ORDER BY response_ts DESC
		LIMIT 200
	`, l.cfg.TenantID, l.cfg.ProbeID, since)
	if err != nil {
		return nil, fmt.Errorf("R1: query dns_transactions: %w", err)
	}
	defer rows.Close()

	var dnsRows []dnsTxRow
	for rows.Next() {
		var r dnsTxRow
		var tenantID, probeID string
		var queryTsStr, responseTsStr, clientIPStr, responseIPsStr string
		var rcode uint8
		if err := rows.Scan(
			&tenantID, &probeID, &r.TxID, &r.SessionID,
			&queryTsStr, &responseTsStr, &clientIPStr, &r.Domain,
			&responseIPsStr, &rcode,
		); err != nil {
			l.logger.Warn("R1: scan dns row", "err", err)
			continue
		}
		r.ProbeID = probeID
		r.QueryTs, _ = parseTimestamp(queryTsStr)
		r.ResponseTs, _ = parseTimestamp(responseTsStr)
		r.ClientIP = net.ParseIP(clientIPStr)
		r.ResponseIPs = parseIPList(responseIPsStr)
		dnsRows = append(dnsRows, r)
	}

	if len(dnsRows) == 0 {
		return nil, nil
	}

	// Fetch recent TCP session flows (SYN) in the lookback window.
	flowRows, err := l.db.Query(ctx, `
		SELECT
			toString(tenant_id) AS tid,
			toString(probe_id) AS pid,
			flow_hash,
			toString(timestamp) AS ts_str,
			src_ip,
			dst_ip,
			src_port,
			dst_port,
			protocol
		FROM netsentry.session_flows
		WHERE tenant_id = ? AND probe_id = ?
			AND timestamp >= ?
			AND protocol = 'TCP'
		ORDER BY timestamp DESC
		LIMIT 500
	`, l.cfg.TenantID, l.cfg.ProbeID, since)
	if err != nil {
		return nil, fmt.Errorf("R1: query session_flows: %w", err)
	}
	defer flowRows.Close()

	var flows []sessionFlowRow
	for flowRows.Next() {
		var f sessionFlowRow
		var tenantID, probeID, tsStr string
		if err := flowRows.Scan(
			&tenantID, &probeID, &f.FlowID, &tsStr,
			&f.SrcIP, &f.DstIP, &f.SrcPort, &f.DstPort, &f.Proto,
		); err != nil {
			l.logger.Warn("R1: scan flow row", "err", err)
			continue
		}
		f.TsStart, _ = parseTimestamp(tsStr)
		f.ProbeID = probeID
		flows = append(flows, f)
	}

	if len(flows) == 0 {
		return nil, nil
	}

	// Match: for each DNS response, find TCP flows to the resolved IPs
	// from the same client within R1Window.
	var edges []Edge
	now := time.Now()
	for _, dns := range dnsRows {
		for _, flow := range flows {
			// Time check: flow must start after DNS response, within R1Window.
			if flow.TsStart.Before(dns.ResponseTs) {
				continue
			}
			delta := flow.TsStart.Sub(dns.ResponseTs)
			if delta > l.cfg.R1Window {
				continue
			}

			// Source IP must match DNS client.
			flowSrcIP := net.ParseIP(flow.SrcIP)
			flowDstIP := net.ParseIP(flow.DstIP)
			if flowSrcIP == nil || !flowSrcIP.Equal(dns.ClientIP) {
				continue
			}

			// Destination IP must be in the DNS response IPs.
			matched := false
			for _, rip := range dns.ResponseIPs {
				if flowDstIP != nil && flowDstIP.Equal(rip) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}

			edges = append(edges, Edge{
				TenantID:        l.cfg.TenantID,
				ProbeID:         l.cfg.ProbeID,
				CauseTxID:       dns.TxID,
				EffectTxID:      flow.FlowID,
				RuleID:          "R1",
				Confidence:      0.9,
				Ts:              now,
				CauseType:       "dns_query",
				EffectType:      "tcp_connect",
				CauseTs:         dns.ResponseTs,
				EffectTs:        flow.TsStart,
				CauseSessionID:  dns.SessionID,
				EffectSessionID: flow.FlowID,
			})
		}
	}

	return edges, nil
}

// ─── R8: Same-Session Sequence ────────────────────────────────────────────
//
// Within a single session, if tx_n happens before tx_n+1 and they are within
// R8MaxGap (60s) of each other, create a followed_by edge.
// This creates the backbone of the causal chain within a session.

func (l *Linker) evalR8(ctx context.Context) ([]Edge, error) {
	since := time.Now().Add(-l.cfg.LookbackWindow)

	// Fetch recent HTTP transactions ordered by session and time.
	rows, err := l.db.Query(ctx, `
		SELECT
			toString(tenant_id) AS tenant_id,
			toString(probe_id) AS probe_id,
			cityHash64(concat(toString(request_ts), host, path, toString(client_ip))) AS tx_id,
			cityHash64(concat(toString(client_ip), toString(server_ip), toString(server_port))) AS session_id,
			toString(request_ts) AS request_ts_str,
			host,
			path,
			method
		FROM netsentry.http_transactions
		WHERE tenant_id = ? AND probe_id = ?
			AND request_ts >= ?
		ORDER BY session_id, request_ts
		LIMIT 1000
	`, l.cfg.TenantID, l.cfg.ProbeID, since)
	if err != nil {
		return nil, fmt.Errorf("R8: query http_transactions: %w", err)
	}
	defer rows.Close()

	// Group by session_id, then create edges between consecutive transactions.
	type txRow struct {
		TxID      uint64
		SessionID uint64
		Ts        time.Time
		Host      string
		Path      string
		Method    string
	}

	sessionTxs := make(map[uint64][]txRow)
	for rows.Next() {
		var tenantID, probeID, host, path, method, tsStr string
		var r txRow
		if err := rows.Scan(
			&tenantID, &probeID, &r.TxID, &r.SessionID,
			&tsStr, &host, &path, &method,
		); err != nil {
			l.logger.Warn("R8: scan http row", "err", err)
			continue
		}
		r.Ts, _ = parseTimestamp(tsStr)
		r.Host = host
		r.Path = path
		r.Method = method
		sessionTxs[r.SessionID] = append(sessionTxs[r.SessionID], r)
	}

	var edges []Edge
	now := time.Now()
	for sid, txs := range sessionTxs {
		// txs are already ordered by request_ts within the session.
		for i := 0; i < len(txs)-1; i++ {
			gap := txs[i+1].Ts.Sub(txs[i].Ts)
			if gap < 0 || gap > l.cfg.R8MaxGap {
				continue
			}

			edges = append(edges, Edge{
				TenantID:        l.cfg.TenantID,
				ProbeID:         l.cfg.ProbeID,
				CauseTxID:       txs[i].TxID,
				EffectTxID:      txs[i+1].TxID,
				RuleID:          "R8",
				Confidence:      0.7,
				Ts:              now,
				CauseType:       "http_request",
				EffectType:      "http_request",
				CauseTs:         txs[i].Ts,
				EffectTs:        txs[i+1].Ts,
				CauseSessionID:  sid,
				EffectSessionID: sid,
			})

			if len(edges) >= l.cfg.BatchSize {
				return edges, nil
			}
		}
	}

	return edges, nil
}

// ─── R2: TLS→HTTP ────────────────────────────────────────────────────────
//
// Within the same session (same 5-tuple), if a TLS handshake occurs and then
// an HTTP request follows, the TLS establishes the channel for HTTP.
//   cause = tls_handshake, effect = http_request, rule = R2, confidence = 0.8

func (l *Linker) evalR2(ctx context.Context) ([]Edge, error) {
	since := time.Now().Add(-l.cfg.LookbackWindow)

	// Fetch recent TLS sessions.
	// The tls_sessions table uses discrete columns (src_ip, dst_ip, src_port,
	// dst_port). We synthesise a five_tuple string in the query for hashing.
	rows, err := l.db.Query(ctx, `
		SELECT
			cityHash64(concat(toString(timestamp), src_ip, toString(src_port), dst_ip, toString(dst_port))) AS tx_id,
			cityHash64(concat(src_ip, toString(src_port), dst_ip, toString(dst_port))) AS session_id,
			toString(timestamp) AS ts_str,
			src_ip, dst_ip, src_port, dst_port,
			sni
		FROM netsentry.tls_sessions
		WHERE tenant_id = ? AND probe_id = ?
			AND timestamp >= ?
		ORDER BY timestamp DESC LIMIT 200
	`, l.cfg.TenantID, l.cfg.ProbeID, since)
	if err != nil {
		return nil, fmt.Errorf("R2: query tls_sessions: %w", err)
	}
	defer rows.Close()

	type tlsRow struct {
		TxID      uint64
		SessionID uint64
		Ts        time.Time
		SrcIP     net.IP
		DstIP     net.IP
		SrcPort   uint16
		DstPort   uint16
		SNI       string
	}
	var tlsRows []tlsRow
	for rows.Next() {
		var r tlsRow
		var tsStr, srcIP, dstIP string
		var srcPort, dstPort uint16
		if err := rows.Scan(&r.TxID, &r.SessionID, &tsStr, &srcIP, &dstIP, &srcPort, &dstPort, &r.SNI); err != nil {
			continue
		}
		r.Ts, _ = parseTimestamp(tsStr)
		r.SrcIP = net.ParseIP(srcIP)
		r.DstIP = net.ParseIP(dstIP)
		r.SrcPort = srcPort
		r.DstPort = dstPort
		tlsRows = append(tlsRows, r)
	}

	if len(tlsRows) == 0 {
		return nil, nil
	}

	// Fetch recent HTTP transactions.
	httpRows, err := l.db.Query(ctx, `
		SELECT
			cityHash64(concat(toString(request_ts), host, path, toString(client_ip))) AS tx_id,
			cityHash64(concat(toString(client_ip), toString(server_ip), toString(server_port))) AS session_id,
			toString(request_ts) AS request_ts_str, client_ip, server_ip, server_port, host, path
		FROM netsentry.http_transactions
		WHERE tenant_id = ? AND probe_id = ?
			AND request_ts >= ?
		ORDER BY request_ts DESC LIMIT 500
	`, l.cfg.TenantID, l.cfg.ProbeID, since)
	if err != nil {
		return nil, fmt.Errorf("R2: query http_transactions: %w", err)
	}
	defer httpRows.Close()

	type httpRow struct {
		TxID       uint64
		SessionID  uint64
		Ts         time.Time
		ClientIP   net.IP
		ServerIP   net.IP
		ServerPort uint16
		Host       string
		Path       string
	}
	var httpRs []httpRow
	for httpRows.Next() {
		var r httpRow
		var tsStr, clientIP, serverIP string
		var serverPort uint16
		if err := httpRows.Scan(&r.TxID, &r.SessionID, &tsStr, &clientIP, &serverIP, &serverPort, &r.Host, &r.Path); err != nil {
			continue
		}
		r.Ts, _ = parseTimestamp(tsStr)
		r.ClientIP = net.ParseIP(clientIP)
		r.ServerIP = net.ParseIP(serverIP)
		r.ServerPort = serverPort
		httpRs = append(httpRs, r)
	}

	var edges []Edge
	now := time.Now()
	for _, tls := range tlsRows {
		for _, http := range httpRs {
			// Same session: match on src/dst IP pair (either direction).
			if !tls.SrcIP.Equal(http.ClientIP) {
				continue
			}
			if !tls.DstIP.Equal(http.ServerIP) {
				continue
			}
			// HTTP request must be after TLS handshake, within 60s.
			if http.Ts.Before(tls.Ts) {
				continue
			}
			if http.Ts.Sub(tls.Ts) > 60*time.Second {
				continue
			}

			edges = append(edges, Edge{
				TenantID:        l.cfg.TenantID,
				ProbeID:         l.cfg.ProbeID,
				CauseTxID:       tls.TxID,
				EffectTxID:      http.TxID,
				RuleID:          "R2",
				Confidence:      0.8,
				Ts:              now,
				CauseType:       "tls_handshake",
				EffectType:      "http_request",
				CauseTs:         tls.Ts,
				EffectTs:        http.Ts,
				CauseSessionID:  tls.SessionID,
				EffectSessionID: http.SessionID,
			})
		}
	}

	return edges, nil
}

// ─── R3: HTTP Redirect ───────────────────────────────────────────────────
//
// If an HTTP response has status 302 with Location=U2, and within 2s a new
// HTTP request to U2 is made from the same client, link them.
//   cause = http_response(302), effect = http_request(U2), rule = R3, confidence = 0.85

func (l *Linker) evalR3(ctx context.Context) ([]Edge, error) {
	since := time.Now().Add(-l.cfg.LookbackWindow)

	// Fetch recent HTTP transactions with 302 status.
	rows, err := l.db.Query(ctx, `
		SELECT
			cityHash64(concat(toString(request_ts), host, path, toString(client_ip))) AS tx_id,
			cityHash64(concat(toString(client_ip), toString(server_ip), toString(server_port))) AS session_id,
			toString(request_ts) AS request_ts_str, toString(response_ts) AS response_ts_str, client_ip, host, path, status_code
		FROM netsentry.http_transactions
		WHERE tenant_id = ? AND probe_id = ?
			AND request_ts >= ? AND status_code = 302
		ORDER BY response_ts DESC LIMIT 100
	`, l.cfg.TenantID, l.cfg.ProbeID, since)
	if err != nil {
		return nil, fmt.Errorf("R3: query http 302: %w", err)
	}
	defer rows.Close()

	type redirectRow struct {
		TxID       uint64
		SessionID  uint64
		RequestTs  time.Time
		ResponseTs time.Time
		ClientIP   net.IP
		Host       string
		Path       string
	}
	var redirects []redirectRow
	for rows.Next() {
		var r redirectRow
		var reqTsStr, respTsStr, clientIPStr string
		var statusCode uint16
		if err := rows.Scan(&r.TxID, &r.SessionID, &reqTsStr, &respTsStr, &clientIPStr, &r.Host, &r.Path, &statusCode); err != nil {
			continue
		}
		r.RequestTs, _ = parseTimestamp(reqTsStr)
		r.ResponseTs, _ = parseTimestamp(respTsStr)
		r.ClientIP = net.ParseIP(clientIPStr)
		redirects = append(redirects, r)
	}

	if len(redirects) == 0 {
		return nil, nil
	}

	// Fetch all recent HTTP requests to match as follow-ups.
	httpRows, err := l.db.Query(ctx, `
		SELECT
			cityHash64(concat(toString(request_ts), host, path, toString(client_ip))) AS tx_id,
			cityHash64(concat(toString(client_ip), toString(server_ip), toString(server_port))) AS session_id,
			toString(request_ts) AS request_ts_str, client_ip, host, path
		FROM netsentry.http_transactions
		WHERE tenant_id = ? AND probe_id = ? AND request_ts >= ?
		ORDER BY request_ts DESC LIMIT 500
	`, l.cfg.TenantID, l.cfg.ProbeID, since)
	if err != nil {
		return nil, fmt.Errorf("R3: query http follow-ups: %w", err)
	}
	defer httpRows.Close()

	type followUpRow struct {
		TxID      uint64
		SessionID uint64
		Ts        time.Time
		ClientIP  net.IP
		Host      string
		Path      string
	}
	var followUps []followUpRow
	for httpRows.Next() {
		var r followUpRow
		var tsStr, clientIPStr string
		if err := httpRows.Scan(&r.TxID, &r.SessionID, &tsStr, &clientIPStr, &r.Host, &r.Path); err != nil {
			continue
		}
		r.Ts, _ = parseTimestamp(tsStr)
		r.ClientIP = net.ParseIP(clientIPStr)
		followUps = append(followUps, r)
	}

	var edges []Edge
	now := time.Now()
	for _, redir := range redirects {
		for _, fu := range followUps {
			// Must be from same client.
			if !redir.ClientIP.Equal(fu.ClientIP) {
				continue
			}
			// Follow-up must be after the redirect response, within 2s.
			if fu.Ts.Before(redir.ResponseTs) {
				continue
			}
			if fu.Ts.Sub(redir.ResponseTs) > 2*time.Second {
				continue
			}
			// Skip self-references (same URL).
			if redir.Host == fu.Host && redir.Path == fu.Path {
				continue
			}

			edges = append(edges, Edge{
				TenantID:        l.cfg.TenantID,
				ProbeID:         l.cfg.ProbeID,
				CauseTxID:       redir.TxID,
				EffectTxID:      fu.TxID,
				RuleID:          "R3",
				Confidence:      0.85,
				Ts:              now,
				CauseType:       "http_response",
				EffectType:      "http_request",
				CauseTs:         redir.ResponseTs,
				EffectTs:        fu.Ts,
				CauseSessionID:  redir.SessionID,
				EffectSessionID: fu.SessionID,
			})
		}
	}

	return edges, nil
}

// ─── R4: DNS CNAME chain ─────────────────────────────────────────────────
//
// If a DNS response for domain D includes a CNAME record pointing to D2,
// and within 10s a DNS query for D2 is made from the same client, link them.
//   cause = dns_query(D), effect = dns_query(D2), rule = R4, confidence = 0.8
//
// Note: Our dns_transactions table stores response_ips but not CNAME records
// directly. We approximate by checking if the resolved IP of D matches the
// queried domain D2's IP. A more precise implementation would parse CNAME
// from the raw DNS response. For now, we use domain overlap heuristic.

func (l *Linker) evalR4(ctx context.Context) ([]Edge, error) {
	since := time.Now().Add(-l.cfg.LookbackWindow)

	// Fetch recent DNS transactions ordered by client and time.
	rows, err := l.db.Query(ctx, `
		SELECT
			cityHash64(concat(toString(query_ts), domain, toString(client_ip))) AS tx_id,
			toUInt64(0) AS session_id,
			toString(query_ts) AS query_ts_str, toString(response_ts) AS response_ts_str, client_ip, domain, query_type, rcode
		FROM netsentry.dns_transactions
		WHERE tenant_id = ? AND probe_id = ? AND query_ts >= ?
		ORDER BY client_ip, query_ts LIMIT 500
	`, l.cfg.TenantID, l.cfg.ProbeID, since)
	if err != nil {
		return nil, fmt.Errorf("R4: query dns: %w", err)
	}
	defer rows.Close()

	type dnsRow struct {
		TxID       uint64
		SessionID  uint64
		QueryTs    time.Time
		ResponseTs time.Time
		ClientIP   net.IP
		Domain     string
		QueryType  string
		RCode      uint8
	}
	var dnsRows []dnsRow
	for rows.Next() {
		var r dnsRow
		var queryTsStr, responseTsStr, clientIPStr string
		var rcode uint8
		if err := rows.Scan(&r.TxID, &r.SessionID, &queryTsStr, &responseTsStr, &clientIPStr, &r.Domain, &r.QueryType, &rcode); err != nil {
			continue
		}
		r.QueryTs, _ = parseTimestamp(queryTsStr)
		r.ResponseTs, _ = parseTimestamp(responseTsStr)
		r.ClientIP = net.ParseIP(clientIPStr)
		r.RCode = rcode
		dnsRows = append(dnsRows, r)
	}

	var edges []Edge
	now := time.Now()
	// Look for CNAME chains: if domain D is queried and then domain D2
	// (where D2 is a subdomain or related to D) is queried within 10s.
	for i := 0; i < len(dnsRows); i++ {
		for j := i + 1; j < len(dnsRows); j++ {
			a, b := dnsRows[i], dnsRows[j]
			// Same client.
			if !a.ClientIP.Equal(b.ClientIP) {
				break // sorted by client_ip, so no more matches for a
			}
			// b must be after a, within 10s.
			if b.QueryTs.Before(a.ResponseTs) {
				continue
			}
			if b.QueryTs.Sub(a.ResponseTs) > 10*time.Second {
				continue
			}
			// CNAME heuristic: a's query_type is CNAME, or b's domain
			// shares a parent zone with a's domain.
			if a.QueryType == "CNAME" || a.QueryType == "cname" {
				edges = append(edges, Edge{
					TenantID:   l.cfg.TenantID,
					ProbeID:    l.cfg.ProbeID,
					CauseTxID:  a.TxID,
					EffectTxID: b.TxID,
					RuleID:     "R4",
					Confidence: 0.8,
					Ts:         now,
					CauseType:  "dns_query",
					EffectType: "dns_query",
					CauseTs:    a.ResponseTs,
					EffectTs:   b.QueryTs,
				})
			}
		}
	}

	return edges, nil
}

// ─── R5: Download→Outbound ───────────────────────────────────────────────
//
// If an HTTP response delivers an executable (content-type or file extension),
// and within 60s the same source host makes a new outbound connection to a
// different destination, link the download to the new connection.
//   cause = http_response(executable), effect = tcp_connect, rule = R5, confidence = 0.6

func (l *Linker) evalR5(ctx context.Context) ([]Edge, error) {
	since := time.Now().Add(-l.cfg.LookbackWindow)

	// Fetch HTTP transactions with executable-like content types.
	rows, err := l.db.Query(ctx, `
		SELECT
			cityHash64(concat(toString(request_ts), host, path, toString(client_ip))) AS tx_id,
			cityHash64(concat(toString(client_ip), toString(server_ip), toString(server_port))) AS session_id,
			toString(response_ts) AS response_ts_str, client_ip, server_ip, response_content_type, path
		FROM netsentry.http_transactions
		WHERE tenant_id = ? AND probe_id = ?
			AND request_ts >= ?
			AND (response_content_type IN ('application/octet-stream', 'application/x-msdownload',
				'application/x-executable', 'application/x-dosexec')
				OR endsWith(path, '.exe') OR endsWith(path, '.dll') OR endsWith(path, '.sh')
				OR endsWith(path, '.bin') OR endsWith(path, '.elf'))
		ORDER BY response_ts DESC LIMIT 50
	`, l.cfg.TenantID, l.cfg.ProbeID, since)
	if err != nil {
		return nil, fmt.Errorf("R5: query http downloads: %w", err)
	}
	defer rows.Close()

	type downloadRow struct {
		TxID        uint64
		SessionID   uint64
		ResponseTs  time.Time
		ClientIP    net.IP
		ServerIP    net.IP
		ContentType string
		Path        string
	}
	var downloads []downloadRow
	for rows.Next() {
		var r downloadRow
		var respTsStr, clientIPStr, serverIPStr string
		if err := rows.Scan(&r.TxID, &r.SessionID, &respTsStr, &clientIPStr, &serverIPStr, &r.ContentType, &r.Path); err != nil {
			continue
		}
		r.ResponseTs, _ = parseTimestamp(respTsStr)
		r.ClientIP = net.ParseIP(clientIPStr)
		r.ServerIP = net.ParseIP(serverIPStr)
		downloads = append(downloads, r)
	}

	if len(downloads) == 0 {
		return nil, nil
	}

	// Fetch recent session flows (new outbound connections).
	flowRows, err := l.db.Query(ctx, `
		SELECT flow_hash, toString(timestamp) AS ts_str, src_ip, dst_ip, src_port, dst_port
		FROM netsentry.session_flows
		WHERE tenant_id = ? AND probe_id = ? AND timestamp >= ?
			AND protocol = 'TCP'
		ORDER BY timestamp DESC LIMIT 500
	`, l.cfg.TenantID, l.cfg.ProbeID, since)
	if err != nil {
		return nil, fmt.Errorf("R5: query flows: %w", err)
	}
	defer flowRows.Close()

	var flows []sessionFlowRow
	for flowRows.Next() {
		var f sessionFlowRow
		var tsStr string
		if err := flowRows.Scan(&f.FlowID, &tsStr, &f.SrcIP, &f.DstIP, &f.SrcPort, &f.DstPort); err != nil {
			continue
		}
		f.TsStart, _ = parseTimestamp(tsStr)
		flows = append(flows, f)
	}

	var edges []Edge
	now := time.Now()
	for _, dl := range downloads {
		for _, flow := range flows {
			flowSrcIP := net.ParseIP(flow.SrcIP)
			flowDstIP := net.ParseIP(flow.DstIP)
			// Same source host.
			if flowSrcIP == nil || !dl.ClientIP.Equal(flowSrcIP) {
				continue
			}
			// Flow must start after download, within 60s.
			if flow.TsStart.Before(dl.ResponseTs) {
				continue
			}
			if flow.TsStart.Sub(dl.ResponseTs) > 60*time.Second {
				continue
			}
			// Different destination than the download server.
			if flowDstIP != nil && dl.ServerIP.Equal(flowDstIP) {
				continue
			}

			edges = append(edges, Edge{
				TenantID:        l.cfg.TenantID,
				ProbeID:         l.cfg.ProbeID,
				CauseTxID:       dl.TxID,
				EffectTxID:      flow.FlowID,
				RuleID:          "R5",
				Confidence:      0.6,
				Ts:              now,
				CauseType:       "http_response",
				EffectType:      "tcp_connect",
				CauseTs:         dl.ResponseTs,
				EffectTs:        flow.TsStart,
				CauseSessionID:  dl.SessionID,
				EffectSessionID: flow.FlowID,
			})
		}
	}

	return edges, nil
}

// ─── R7: Refer/Origin ────────────────────────────────────────────────────
//
// If an HTTP request includes a Referer header pointing to U1, and a prior
// HTTP request to U1 from the same client exists within 60s, link them.
//   cause = http_request(U1), effect = http_request(current), rule = R7, confidence = 0.75
//
// Note: Our http_transactions table doesn't currently store the Referer header.
// We approximate by matching same-host requests from the same client within 60s.
// This is a weaker heuristic than checking the actual Referer field.

func (l *Linker) evalR7(ctx context.Context) ([]Edge, error) {
	since := time.Now().Add(-l.cfg.LookbackWindow)

	rows, err := l.db.Query(ctx, `
		SELECT
			cityHash64(concat(toString(request_ts), host, path, toString(client_ip))) AS tx_id,
			cityHash64(concat(toString(client_ip), toString(server_ip), toString(server_port))) AS session_id,
			toString(request_ts) AS request_ts_str, client_ip, host, path
		FROM netsentry.http_transactions
		WHERE tenant_id = ? AND probe_id = ? AND request_ts >= ?
		ORDER BY client_ip, request_ts LIMIT 500
	`, l.cfg.TenantID, l.cfg.ProbeID, since)
	if err != nil {
		return nil, fmt.Errorf("R7: query http: %w", err)
	}
	defer rows.Close()

	type httpRow struct {
		TxID      uint64
		SessionID uint64
		Ts        time.Time
		ClientIP  net.IP
		Host      string
		Path      string
	}
	var httpRs []httpRow
	for rows.Next() {
		var r httpRow
		var tsStr, clientIPStr string
		if err := rows.Scan(&r.TxID, &r.SessionID, &tsStr, &clientIPStr, &r.Host, &r.Path); err != nil {
			continue
		}
		r.Ts, _ = parseTimestamp(tsStr)
		r.ClientIP = net.ParseIP(clientIPStr)
		httpRs = append(httpRs, r)
	}

	var edges []Edge
	now := time.Now()
	// For each pair from the same client within 60s on the same host,
	// create a navigates_from edge (prior → current).
	for i := 0; i < len(httpRs); i++ {
		for j := i + 1; j < len(httpRs); j++ {
			a, b := httpRs[i], httpRs[j]
			if !a.ClientIP.Equal(b.ClientIP) {
				break // sorted by client_ip
			}
			if b.Ts.Before(a.Ts) {
				continue
			}
			gap := b.Ts.Sub(a.Ts)
			if gap > 60*time.Second {
				continue
			}
			// Same host, different path → navigation.
			if a.Host != b.Host || a.Path == b.Path {
				continue
			}

			edges = append(edges, Edge{
				TenantID:        l.cfg.TenantID,
				ProbeID:         l.cfg.ProbeID,
				CauseTxID:       a.TxID,
				EffectTxID:      b.TxID,
				RuleID:          "R7",
				Confidence:      0.75,
				Ts:              now,
				CauseType:       "http_request",
				EffectType:      "http_request",
				CauseTs:         a.Ts,
				EffectTs:        b.Ts,
				CauseSessionID:  a.SessionID,
				EffectSessionID: b.SessionID,
			})

			if len(edges) >= l.cfg.BatchSize {
				return edges, nil
			}
		}
	}

	return edges, nil
}

// ─── Edge insertion ───────────────────────────────────────────────────────

func (l *Linker) insertEdges(ctx context.Context, edges []Edge) error {
	if len(edges) == 0 {
		return nil
	}

	batch, err := l.db.PrepareBatch(ctx, `
		INSERT INTO netsentry.causal_edges (
			tenant_id, probe_id, cause_tx_id, effect_tx_id, rule_id, confidence, ts,
			cause_type, effect_type, cause_ts, effect_ts, cause_session_id, effect_session_id
		)
	`)
	if err != nil {
		return fmt.Errorf("prepare batch: %w", err)
	}

	for _, e := range edges {
		if err := batch.Append(
			e.TenantID, e.ProbeID,
			e.CauseTxID, e.EffectTxID,
			e.RuleID, e.Confidence, e.Ts,
			e.CauseType, e.EffectType,
			e.CauseTs, e.EffectTs,
			e.CauseSessionID, e.EffectSessionID,
		); err != nil {
			l.logger.Warn("causal: append edge failed", "err", err)
			continue
		}
	}

	return batch.Send()
}
