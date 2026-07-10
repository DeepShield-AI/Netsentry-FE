// clickhouse_query_history.go — read-side history queries for the
// per-protocol session tables (session_flows, dns/http/tls/icmp_sessions)
// and alert_logs. These power the dashboard's "history" mode so that data
// survives an agent restart (the in-memory rings only hold data captured
// since boot).
//
// Same conventions as clickhouse_query.go: synchronous, NOT part of the
// Store interface, always scoped to the agent's (tenant_id, probe_id).

package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"netsentry/probe/agent/pkg/model"
)

// HistQuery is the shared filter/pagination bag for every history table.
type HistQuery struct {
	Since     time.Time // inclusive lower bound on timestamp
	Until     time.Time // exclusive upper bound; zero = now
	Search    string    // substring filter (columns depend on the table)
	Direction string    // optional: inbound/outbound/internal/unknown
	Level     string    // alerts only: info/warning/error/critical
	Limit     int       // 1..1000, default 100
	Offset    int

	// ── Forensic ("hunt") structured filters — used by HuntFlows only.
	// Empty/zero fields are ignored. They map to indexed session_flows
	// columns so an analyst can pull the matching sessions' full traffic.
	IP       string // matches src_ip OR dst_ip (exact)
	Port     int    // matches src_port OR dst_port; 0 = ignore
	Proto    string // L4 protocol name: TCP/UDP/ICMP/... (protocol column)
	AppProto string // nDPI app_proto, e.g. "TLS"/"YOUTUBE" (exact, case-insensitive)
	Category string // nDPI category, e.g. "VPN"/"Malware" (exact, case-insensitive)
	Process  string // process_name substring
	RiskBit  int    // bitTest(ndpi_risk, bit); -1 = ignore
	RiskOnly bool   // ndpi_risk != 0
}

func (q *HistQuery) applyDefaults() {
	if q.Limit <= 0 || q.Limit > 10000 {
		q.Limit = 100
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	if q.Until.IsZero() {
		q.Until = time.Now().Add(1 * time.Minute)
	}
	if q.Since.IsZero() {
		q.Since = q.Until.Add(-24 * time.Hour)
	}
}

// baseWhere builds the tenant/probe/time-window clause shared by every
// table, plus an optional direction filter. `tsCol` is the timestamp
// column name (timestamp / query_ts / request_ts). Extra per-table clauses
// are appended by the caller via the returned slices.
func baseWhere(cfg Config, q HistQuery, tsCol string) ([]string, []any) {
	clauses := []string{
		"tenant_id = ?", "probe_id = ?",
		tsCol + " >= ?", tsCol + " < ?",
	}
	args := []any{cfg.TenantID, cfg.ProbeID, q.Since, q.Until}
	if d := strings.TrimSpace(q.Direction); d != "" {
		clauses = append(clauses, "direction = ?")
		args = append(args, d)
	}
	return clauses, args
}

func finishWhere(clauses []string) string { return "WHERE " + strings.Join(clauses, " AND ") }

// trimFixed converts a zero-padded FixedString (ja3_md5 / cert_sha1) back
// to its logical value. padFixed pads short/empty values with '0', so an
// all-zero string means "no data".
func trimFixed(s string) string {
	if strings.Trim(s, "0") == "" {
		return ""
	}
	return s
}

// ───── session_flows ──────────────────────────────────────────────────────

// QueryFlows returns historical flows matching q, plus the total count.
func (c *ClickHouse) QueryFlows(ctx context.Context, q HistQuery) ([]*model.Flow, uint64, error) {
	q.applyDefaults()
	clauses, args := baseWhere(c.cfg, q, "timestamp")
	if s := strings.TrimSpace(q.Search); s != "" {
		clauses = append(clauses,
			"(positionCaseInsensitive(src_ip, ?) > 0 "+
				"OR positionCaseInsensitive(dst_ip, ?) > 0 "+
				"OR positionCaseInsensitive(app_proto, ?) > 0 "+
				"OR positionCaseInsensitive(master_proto, ?) > 0 "+
				"OR positionCaseInsensitive(session_type, ?) > 0)")
		args = append(args, s, s, s, s, s)
	}
	where := finishWhere(clauses)

	var total uint64
	if err := c.conn.QueryRow(ctx,
		"SELECT count() FROM netsentry.session_flows "+where, args...,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("flows count: %w", err)
	}

	rowsQ := flowsSelectCols + "FROM netsentry.session_flows " + where +
		" ORDER BY timestamp DESC LIMIT ? OFFSET ?"
	args = append(args, q.Limit, q.Offset)

	rows, err := c.conn.Query(ctx, rowsQ, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("flows query: %w", err)
	}
	defer rows.Close()
	out, err := scanFlowRows(rows, q.Limit)
	if err != nil {
		return nil, 0, err
	}
	return out, total, rows.Err()
}

// flowsSelectCols is the shared column list for session_flows reads.
const flowsSelectCols = "SELECT timestamp, src_ip, dst_ip, src_port, dst_port, protocol, " +
	"packet_count, bytes_count, duration_ms, session_type, process_pid, process_name, " +
	"direction, process_exe, flow_hash, master_proto, app_proto, category, ndpi_risk, ndpi_final, host_server_name, segment_ids "

// scanFlowRows decodes session_flows rows into model.Flow values.
func scanFlowRows(rows interface {
	Next() bool
	Scan(...any) error
}, hint int) ([]*model.Flow, error) {
	out := make([]*model.Flow, 0, hint)
	for rows.Next() {
		var (
			f            model.Flow
			srcIP, dstIP string
			ndpiFinal    uint8
		)
		if err := rows.Scan(
			&f.Timestamp, &srcIP, &dstIP, &f.FiveTuple.SrcPort, &f.FiveTuple.DstPort, &f.FiveTuple.Protocol,
			&f.PacketCount, &f.BytesCount, &f.DurationMs, &f.SessionType, &f.ProcessPID, &f.ProcessName,
			&f.Direction, &f.ProcessExe, &f.FlowHash, &f.MasterProto, &f.AppProto, &f.Category, &f.NdpiRisk, &ndpiFinal,
			&f.Host, &f.SegmentIDs,
		); err != nil {
			return nil, fmt.Errorf("flows scan: %w", err)
		}
		f.FiveTuple.SrcIP = srcIP
		f.FiveTuple.DstIP = dstIP
		f.NdpiFinal = ndpiFinal != 0
		out = append(out, &f)
	}
	return out, nil
}

// HuntFlows is the forensic query behind the dashboard's Hunt page. It applies
// the structured field filters in q (IP/port/proto/app_proto/category/process/
// risk) on top of the shared tenant/probe/time window, returning the matching
// session_flows rows plus a total count. Every returned row carries the full
// five-tuple + flow_hash, which the Hunt page feeds to /pcap/sessions to pull
// the corresponding full traffic.
func (c *ClickHouse) HuntFlows(ctx context.Context, q HistQuery) ([]*model.Flow, uint64, error) {
	q.applyDefaults()
	clauses, args := baseWhere(c.cfg, q, "timestamp")

	if ip := strings.TrimSpace(q.IP); ip != "" {
		clauses = append(clauses, "(src_ip = ? OR dst_ip = ?)")
		args = append(args, ip, ip)
	}
	if q.Port > 0 && q.Port <= 65535 {
		clauses = append(clauses, "(src_port = ? OR dst_port = ?)")
		args = append(args, uint16(q.Port), uint16(q.Port))
	}
	if p := strings.TrimSpace(q.Proto); p != "" {
		clauses = append(clauses, "upper(protocol) = upper(?)")
		args = append(args, p)
	}
	if ap := strings.TrimSpace(q.AppProto); ap != "" {
		clauses = append(clauses, "upper(app_proto) = upper(?)")
		args = append(args, ap)
	}
	if cat := strings.TrimSpace(q.Category); cat != "" {
		clauses = append(clauses, "upper(category) = upper(?)")
		args = append(args, cat)
	}
	if pr := strings.TrimSpace(q.Process); pr != "" {
		clauses = append(clauses, "positionCaseInsensitive(process_name, ?) > 0")
		args = append(args, pr)
	}
	if q.RiskBit >= 0 && q.RiskBit < 64 {
		clauses = append(clauses, "bitTest(ndpi_risk, ?) = 1")
		args = append(args, q.RiskBit)
	} else if q.RiskOnly {
		clauses = append(clauses, "ndpi_risk != 0")
	}
	if s := strings.TrimSpace(q.Search); s != "" {
		clauses = append(clauses,
			"(positionCaseInsensitive(src_ip, ?) > 0 "+
				"OR positionCaseInsensitive(dst_ip, ?) > 0 "+
				"OR positionCaseInsensitive(app_proto, ?) > 0 "+
				"OR positionCaseInsensitive(master_proto, ?) > 0 "+
				"OR positionCaseInsensitive(session_type, ?) > 0)")
		args = append(args, s, s, s, s, s)
	}
	where := finishWhere(clauses)

	var total uint64
	if err := c.conn.QueryRow(ctx,
		"SELECT count() FROM netsentry.session_flows "+where, args...,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("hunt count: %w", err)
	}

	rowsQ := flowsSelectCols + "FROM netsentry.session_flows " + where +
		" ORDER BY timestamp DESC LIMIT ? OFFSET ?"
	args = append(args, q.Limit, q.Offset)
	rows, err := c.conn.Query(ctx, rowsQ, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("hunt query: %w", err)
	}
	defer rows.Close()
	out, err := scanFlowRows(rows, q.Limit)
	if err != nil {
		return nil, 0, err
	}
	return out, total, rows.Err()
}

// ───── dns_sessions ─────────────────────────────────────────────────────

func (c *ClickHouse) QueryDNSSessions(ctx context.Context, q HistQuery) ([]*model.Session, uint64, error) {
	q.applyDefaults()
	clauses, args := baseWhere(c.cfg, q, "timestamp")
	if s := strings.TrimSpace(q.Search); s != "" {
		clauses = append(clauses,
			"(positionCaseInsensitive(domain, ?) > 0 "+
				"OR positionCaseInsensitive(src_ip, ?) > 0 "+
				"OR positionCaseInsensitive(dst_ip, ?) > 0)")
		args = append(args, s, s, s)
	}
	where := finishWhere(clauses)

	var total uint64
	if err := c.conn.QueryRow(ctx,
		"SELECT count() FROM netsentry.dns_sessions "+where, args...,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("dns count: %w", err)
	}

	rowsQ := "SELECT timestamp, src_ip, dst_ip, src_port, dst_port, domain, query_type, " +
		"response_ip, process_pid, process_name, direction " +
		"FROM netsentry.dns_sessions " + where +
		" ORDER BY timestamp DESC LIMIT ? OFFSET ?"
	args = append(args, q.Limit, q.Offset)

	rows, err := c.conn.Query(ctx, rowsQ, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("dns query: %w", err)
	}
	defer rows.Close()

	out := make([]*model.Session, 0, q.Limit)
	for rows.Next() {
		var (
			s            model.Session
			srcIP, dstIP string
			respIP       string
		)
		if err := rows.Scan(
			&s.Timestamp, &srcIP, &dstIP, &s.FiveTuple.SrcPort, &s.FiveTuple.DstPort,
			&s.Domain, &s.QueryType, &respIP, &s.ProcessPID, &s.ProcessName, &s.Direction,
		); err != nil {
			return nil, 0, fmt.Errorf("dns scan: %w", err)
		}
		s.Type = "DNS"
		s.FiveTuple.Protocol = "UDP"
		s.FiveTuple.SrcIP = srcIP
		s.FiveTuple.DstIP = dstIP
		if respIP != "" && respIP != "::" {
			s.ResponseIP = respIP
		}
		out = append(out, &s)
	}
	return out, total, rows.Err()
}

// ───── http_sessions ────────────────────────────────────────────────────

func (c *ClickHouse) QueryHTTPSessions(ctx context.Context, q HistQuery) ([]*model.Session, uint64, error) {
	q.applyDefaults()
	clauses, args := baseWhere(c.cfg, q, "timestamp")
	if s := strings.TrimSpace(q.Search); s != "" {
		clauses = append(clauses,
			"(positionCaseInsensitive(host, ?) > 0 OR positionCaseInsensitive(path, ?) > 0 "+
				"OR positionCaseInsensitive(dst_ip, ?) > 0)")
		args = append(args, s, s, s)
	}
	where := finishWhere(clauses)

	var total uint64
	if err := c.conn.QueryRow(ctx,
		"SELECT count() FROM netsentry.http_sessions "+where, args...,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("http count: %w", err)
	}

	rowsQ := "SELECT timestamp, src_ip, dst_ip, src_port, dst_port, method, host, path, " +
		"status_code, user_agent, content_type, process_pid, process_name, direction " +
		"FROM netsentry.http_sessions " + where +
		" ORDER BY timestamp DESC LIMIT ? OFFSET ?"
	args = append(args, q.Limit, q.Offset)

	rows, err := c.conn.Query(ctx, rowsQ, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("http query: %w", err)
	}
	defer rows.Close()

	out := make([]*model.Session, 0, q.Limit)
	for rows.Next() {
		var (
			s            model.Session
			srcIP, dstIP string
			status       uint16
		)
		if err := rows.Scan(
			&s.Timestamp, &srcIP, &dstIP, &s.FiveTuple.SrcPort, &s.FiveTuple.DstPort,
			&s.Method, &s.Host, &s.Path, &status, &s.UserAgent, &s.ContentType,
			&s.ProcessPID, &s.ProcessName, &s.Direction,
		); err != nil {
			return nil, 0, fmt.Errorf("http scan: %w", err)
		}
		s.Type = "HTTP"
		s.FiveTuple.Protocol = "TCP"
		s.FiveTuple.SrcIP = srcIP
		s.FiveTuple.DstIP = dstIP
		s.StatusCode = int(status)
		out = append(out, &s)
	}
	return out, total, rows.Err()
}

// ───── tls_sessions ─────────────────────────────────────────────────────

func (c *ClickHouse) QueryTLSSessions(ctx context.Context, q HistQuery) ([]*model.Session, uint64, error) {
	q.applyDefaults()
	clauses, args := baseWhere(c.cfg, q, "timestamp")
	if s := strings.TrimSpace(q.Search); s != "" {
		clauses = append(clauses,
			"(positionCaseInsensitive(sni, ?) > 0 "+
				"OR positionCaseInsensitive(dst_ip, ?) > 0)")
		args = append(args, s, s)
	}
	where := finishWhere(clauses)

	var total uint64
	if err := c.conn.QueryRow(ctx,
		"SELECT count() FROM netsentry.tls_sessions "+where, args...,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("tls count: %w", err)
	}

	rowsQ := "SELECT timestamp, src_ip, dst_ip, src_port, dst_port, sni, ja3_md5, cert_sha1, " +
		"process_pid, process_name, direction, " +
		"tls_version, cipher_suite, alpn, ja3s, cert_subject, cert_issuer, cert_not_before, cert_not_after, cert_self_signed, tcp_connect_ms, tls_handshake_ms " +
		"FROM netsentry.tls_sessions " + where +
		" ORDER BY timestamp DESC LIMIT ? OFFSET ?"
	args = append(args, q.Limit, q.Offset)

	rows, err := c.conn.Query(ctx, rowsQ, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("tls query: %w", err)
	}
	defer rows.Close()

	out := make([]*model.Session, 0, q.Limit)
	for rows.Next() {
		var (
			s            model.Session
			srcIP, dstIP string
			ja3, cert    string
			ja3s         string
			selfSigned   uint8
		)
		if err := rows.Scan(
			&s.Timestamp, &srcIP, &dstIP, &s.FiveTuple.SrcPort, &s.FiveTuple.DstPort,
			&s.SNI, &ja3, &cert, &s.ProcessPID, &s.ProcessName, &s.Direction,
			&s.TLSVersion, &s.CipherSuite, &s.ALPN, &ja3s, &s.CertSubject, &s.CertIssuer,
			&s.CertNotBefore, &s.CertNotAfter, &selfSigned, &s.TCPConnectMs, &s.TLSHandshakeMs,
		); err != nil {
			return nil, 0, fmt.Errorf("tls scan: %w", err)
		}
		s.Type = "TLS"
		s.FiveTuple.Protocol = "TCP"
		s.FiveTuple.SrcIP = srcIP
		s.FiveTuple.DstIP = dstIP
		s.JA3 = trimFixed(ja3)
		s.CertSHA1 = trimFixed(cert)
		s.JA3S = trimFixed(ja3s)
		s.CertSelfSigned = selfSigned != 0
		out = append(out, &s)
	}
	return out, total, rows.Err()
}

// ───── icmp_sessions ────────────────────────────────────────────────────

func (c *ClickHouse) QueryICMPSessions(ctx context.Context, q HistQuery) ([]*model.Session, uint64, error) {
	q.applyDefaults()
	clauses, args := baseWhere(c.cfg, q, "timestamp")
	if s := strings.TrimSpace(q.Search); s != "" {
		clauses = append(clauses,
			"(positionCaseInsensitive(src_ip, ?) > 0 "+
				"OR positionCaseInsensitive(dst_ip, ?) > 0)")
		args = append(args, s, s)
	}
	where := finishWhere(clauses)

	var total uint64
	if err := c.conn.QueryRow(ctx,
		"SELECT count() FROM netsentry.icmp_sessions "+where, args...,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("icmp count: %w", err)
	}

	rowsQ := "SELECT timestamp, src_ip, dst_ip, icmp_type, icmp_code, icmp_seq, payload_size, " +
		"process_pid, process_name, direction " +
		"FROM netsentry.icmp_sessions " + where +
		" ORDER BY timestamp DESC LIMIT ? OFFSET ?"
	args = append(args, q.Limit, q.Offset)

	rows, err := c.conn.Query(ctx, rowsQ, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("icmp query: %w", err)
	}
	defer rows.Close()

	out := make([]*model.Session, 0, q.Limit)
	for rows.Next() {
		var (
			s            model.Session
			srcIP, dstIP string
			payload      uint32
		)
		if err := rows.Scan(
			&s.Timestamp, &srcIP, &dstIP, &s.ICMPType, &s.ICMPCode, &s.ICMPSeq, &payload,
			&s.ProcessPID, &s.ProcessName, &s.Direction,
		); err != nil {
			return nil, 0, fmt.Errorf("icmp scan: %w", err)
		}
		s.Type = "ICMP"
		s.FiveTuple.Protocol = "ICMP"
		s.FiveTuple.SrcIP = srcIP
		s.FiveTuple.DstIP = dstIP
		s.PayloadSize = int(payload)
		out = append(out, &s)
	}
	return out, total, rows.Err()
}

// ───── alert_logs ───────────────────────────────────────────────────────

func (c *ClickHouse) QueryAlerts(ctx context.Context, q HistQuery) ([]*model.Alert, uint64, error) {
	q.applyDefaults()
	clauses, args := baseWhere(c.cfg, q, "timestamp")
	if lvl := strings.TrimSpace(q.Level); lvl != "" {
		clauses = append(clauses, "alert_level = ?")
		args = append(args, lvl)
	}
	if s := strings.TrimSpace(q.Search); s != "" {
		clauses = append(clauses,
			"(positionCaseInsensitive(rule_name, ?) > 0 OR positionCaseInsensitive(details, ?) > 0 "+
				"OR positionCaseInsensitive(domain, ?) > 0 "+
				"OR positionCaseInsensitive(src_ip, ?) > 0 "+
				"OR positionCaseInsensitive(dst_ip, ?) > 0)")
		args = append(args, s, s, s, s, s)
	}
	where := finishWhere(clauses)

	var total uint64
	if err := c.conn.QueryRow(ctx,
		"SELECT count() FROM netsentry.alert_logs "+where, args...,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("alerts count: %w", err)
	}

	rowsQ := "SELECT timestamp, rule_id, rule_name, rule_type, alert_level, src_ip, dst_ip, " +
		"protocol, domain, url, details, flow_hash " +
		"FROM netsentry.alert_logs " + where +
		" ORDER BY timestamp DESC LIMIT ? OFFSET ?"
	args = append(args, q.Limit, q.Offset)

	rows, err := c.conn.Query(ctx, rowsQ, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("alerts query: %w", err)
	}
	defer rows.Close()

	out := make([]*model.Alert, 0, q.Limit)
	for rows.Next() {
		var (
			a            model.Alert
			srcIP, dstIP string
		)
		if err := rows.Scan(
			&a.Timestamp, &a.RuleID, &a.RuleName, &a.RuleType, &a.AlertLevel,
			&srcIP, &dstIP, &a.FiveTuple.Protocol, &a.Domain, &a.URL, &a.Details, &a.FlowHash,
		); err != nil {
			return nil, 0, fmt.Errorf("alerts scan: %w", err)
		}
		a.FiveTuple.SrcIP = srcIP
		a.FiveTuple.DstIP = dstIP
		out = append(out, &a)
	}
	return out, total, rows.Err()
}

// ───── ssh_sessions ──────────────────────────────────────────────────────

func (c *ClickHouse) QuerySSHSessions(ctx context.Context, q HistQuery) ([]*model.Session, uint64, error) {
	q.applyDefaults()
	clauses, args := baseWhere(c.cfg, q, "timestamp")
	if s := strings.TrimSpace(q.Search); s != "" {
		clauses = append(clauses,
			"(positionCaseInsensitive(src_ip, ?) > 0 "+
				"OR positionCaseInsensitive(dst_ip, ?) > 0 "+
				"OR positionCaseInsensitive(client_banner, ?) > 0 "+
				"OR positionCaseInsensitive(server_banner, ?) > 0)")
		args = append(args, s, s, s, s)
	}
	where := finishWhere(clauses)

	var total uint64
	if err := c.conn.QueryRow(ctx,
		"SELECT count() FROM netsentry.ssh_sessions "+where, args...,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("ssh count: %w", err)
	}

	rowsQ := "SELECT timestamp, src_ip, dst_ip, src_port, dst_port, " +
		"client_banner, server_banner, auth_method, auth_result, " +
		"client_version, server_version, process_pid, process_name, direction " +
		"FROM netsentry.ssh_sessions " + where +
		" ORDER BY timestamp DESC LIMIT ? OFFSET ?"
	args = append(args, q.Limit, q.Offset)

	rows, err := c.conn.Query(ctx, rowsQ, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("ssh query: %w", err)
	}
	defer rows.Close()

	out := make([]*model.Session, 0, q.Limit)
	for rows.Next() {
		var (
			s            model.Session
			srcIP, dstIP string
		)
		if err := rows.Scan(
			&s.Timestamp, &srcIP, &dstIP, &s.FiveTuple.SrcPort, &s.FiveTuple.DstPort,
			&s.SSHClientBanner, &s.SSHServerBanner, &s.SSHAuthMethod, &s.AuthResult,
			&s.SSHClientVersion, &s.SSHServerVersion,
			&s.ProcessPID, &s.ProcessName, &s.Direction,
		); err != nil {
			return nil, 0, fmt.Errorf("ssh scan: %w", err)
		}
		s.Type = "SSH"
		s.AuthProto = "SSH"
		s.FiveTuple.Protocol = "TCP"
		s.FiveTuple.SrcIP = srcIP
		s.FiveTuple.DstIP = dstIP
		out = append(out, &s)
	}
	return out, total, rows.Err()
}

// ───── syslog_sessions ───────────────────────────────────────────────────

func (c *ClickHouse) QuerySyslogSessions(ctx context.Context, q HistQuery) ([]*model.Session, uint64, error) {
	q.applyDefaults()
	clauses, args := baseWhere(c.cfg, q, "timestamp")
	if s := strings.TrimSpace(q.Search); s != "" {
		clauses = append(clauses,
			"(positionCaseInsensitive(src_ip, ?) > 0 "+
				"OR positionCaseInsensitive(hostname, ?) > 0 "+
				"OR positionCaseInsensitive(tag, ?) > 0 "+
				"OR positionCaseInsensitive(message, ?) > 0)")
		args = append(args, s, s, s, s)
	}
	where := finishWhere(clauses)

	var total uint64
	if err := c.conn.QueryRow(ctx,
		"SELECT count() FROM netsentry.syslog_sessions "+where, args...,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("syslog count: %w", err)
	}

	rowsQ := "SELECT timestamp, src_ip, dst_ip, src_port, dst_port, " +
		"facility, severity, hostname, tag, message, " +
		"process_pid, process_name, direction " +
		"FROM netsentry.syslog_sessions " + where +
		" ORDER BY timestamp DESC LIMIT ? OFFSET ?"
	args = append(args, q.Limit, q.Offset)

	rows, err := c.conn.Query(ctx, rowsQ, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("syslog query: %w", err)
	}
	defer rows.Close()

	out := make([]*model.Session, 0, q.Limit)
	for rows.Next() {
		var (
			s            model.Session
			srcIP, dstIP string
		)
		if err := rows.Scan(
			&s.Timestamp, &srcIP, &dstIP, &s.FiveTuple.SrcPort, &s.FiveTuple.DstPort,
			&s.SyslogFacility, &s.SyslogSeverity, &s.SyslogHostname, &s.SyslogTag, &s.SyslogMessage,
			&s.ProcessPID, &s.ProcessName, &s.Direction,
		); err != nil {
			return nil, 0, fmt.Errorf("syslog scan: %w", err)
		}
		s.Type = "Syslog"
		s.FiveTuple.Protocol = "UDP"
		s.FiveTuple.SrcIP = srcIP
		s.FiveTuple.DstIP = dstIP
		out = append(out, &s)
	}
	return out, total, rows.Err()
}

// ───── netbios_sessions ──────────────────────────────────────────────────

func (c *ClickHouse) QueryNetBIOSSessions(ctx context.Context, q HistQuery) ([]*model.Session, uint64, error) {
	q.applyDefaults()
	clauses, args := baseWhere(c.cfg, q, "timestamp")
	if s := strings.TrimSpace(q.Search); s != "" {
		clauses = append(clauses,
			"(positionCaseInsensitive(src_ip, ?) > 0 "+
				"OR positionCaseInsensitive(dst_ip, ?) > 0 "+
				"OR positionCaseInsensitive(nbns_name, ?) > 0)")
		args = append(args, s, s, s)
	}
	where := finishWhere(clauses)

	var total uint64
	if err := c.conn.QueryRow(ctx,
		"SELECT count() FROM netsentry.netbios_sessions "+where, args...,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("netbios count: %w", err)
	}

	rowsQ := "SELECT timestamp, src_ip, dst_ip, src_port, dst_port, " +
		"protocol, nbns_name, nbns_type, service_type, operation, resource, status, " +
		"process_pid, process_name, direction " +
		"FROM netsentry.netbios_sessions " + where +
		" ORDER BY timestamp DESC LIMIT ? OFFSET ?"
	args = append(args, q.Limit, q.Offset)

	rows, err := c.conn.Query(ctx, rowsQ, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("netbios query: %w", err)
	}
	defer rows.Close()

	out := make([]*model.Session, 0, q.Limit)
	for rows.Next() {
		var (
			s            model.Session
			srcIP, dstIP string
			proto        string
		)
		if err := rows.Scan(
			&s.Timestamp, &srcIP, &dstIP, &s.FiveTuple.SrcPort, &s.FiveTuple.DstPort,
			&proto, &s.NBNSName, &s.NBNSType, &s.NBNSService, &s.NBNSOperation, &s.NBNSResource, &s.NBNSStatus,
			&s.ProcessPID, &s.ProcessName, &s.Direction,
		); err != nil {
			return nil, 0, fmt.Errorf("netbios scan: %w", err)
		}
		s.Type = "NetBIOS"
		s.FiveTuple.Protocol = proto
		s.FiveTuple.SrcIP = srcIP
		s.FiveTuple.DstIP = dstIP
		out = append(out, &s)
	}
	return out, total, rows.Err()
}
