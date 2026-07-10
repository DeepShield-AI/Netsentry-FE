// clickhouse.go: ClickHouse-backed Store implementation.
//
// Uses clickhouse-go/v2 native protocol with column-wise PrepareBatch +
// Append. This is ~10x faster than RowBinary or HTTP/JSON inserts and is
// the recommended high-throughput path.
//
// Connection lifecycle: New() opens the conn pool eagerly so we fail fast
// on misconfiguration. The driver itself maintains the pool and reconnects
// on transient failures, so per-batch errors usually mean schema mismatch
// or invalid data — those will surface in Stats.BatchFail and the agent
// keeps running.

package store

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"reflect"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"netsentry/probe/agent/pkg/model"
)

// ndpiFinalInt converts the NdpiFinal boolean to the UInt8 column value.
func ndpiFinalInt(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

// prepareBatchFn wraps conn.PrepareBatch with optional async_insert settings.
type prepareBatchFn func(conn driver.Conn, ctx context.Context, sql string) (driver.Batch, error)

// Config configures a ClickHouse-backed Store.
type Config struct {
	// DSN is parsed by clickhouse-go/v2. Examples:
	//   "clickhouse://default:@127.0.0.1:9000/netsentry"
	//   "clickhouse://user:pass@host:9000/netsentry?dial_timeout=2s"
	DSN string

	// TenantID and ProbeID are stamped into every row. These are part of
	// every table's PARTITION BY / ORDER BY in the schema.
	TenantID string
	ProbeID  string

	// Tunables (zero values fall back to defaults).
	QueueCap      int           // per-table buffered channel size (overridden by per-priority caps if set)
	BatchRows     int           // flush at this many rows, default 5000
	FlushInterval time.Duration // flush after this much time, default 1s
	DialTimeout   time.Duration // initial connection timeout, default 5s

	// Priority-based queue caps. If zero, falls back to QueueCap or defaults.
	QueueCapHigh   int // alerts, dns_sessions — default 65536
	QueueCapNormal int // http/tls/icmp sessions, flows, transactions — default 16384
	QueueCapLow    int // l2_frames, flow_features — default 4096

	// BackpressureTimeout is how long push() waits when the queue is full
	// before dropping. 0 means pure non-blocking (legacy). Default 100ms.
	BackpressureTimeout time.Duration

	// FlushConns: number of independent ClickHouse connections for parallel
	// flushing. Each batcher uses a round-robin connection. Default 3.
	FlushConns int

	// AsyncInsert enables ClickHouse server-side batching via async_insert.
	// When true, small batches are sent to the server which groups them
	// internally, reducing RTT overhead. Requires ClickHouse >= 21.11.
	// Default: false (safe fallback).
	AsyncInsert bool

	// AsyncInsertWait controls whether Send() waits for the server to flush.
	// false = fire-and-forget (lowest latency, data is durable on server).
	// true = wait for server confirmation (slower but confirms insertion).
	// Default: false.
	AsyncInsertWait bool

	// AdaptiveBackpressure enables dynamic pushTimeout adjustment based on
	// recent flush latency. When flush latency rises, pushTimeout increases
	// to absorb CH slowdowns; when latency drops, it decreases back.
	// Default: true.
	AdaptiveBackpressure bool
}

const (
	DefaultQueueCap            = 4096
	DefaultQueueCapHigh        = 65536
	DefaultQueueCapNormal      = 16384
	DefaultQueueCapLow         = 4096
	DefaultBatchRows           = 5000
	DefaultFlushInterval       = 1 * time.Second
	DefaultDialTimeout         = 5 * time.Second
	DefaultBackpressureTimeout = 500 * time.Millisecond
	DefaultFlushConns          = 3
)

// ClickHouse is the production Store implementation. It owns multiple
// connections for parallel flushing and one batcher goroutine per table.
type ClickHouse struct {
	conn      driver.Conn   // primary conn (queries, default flush)
	flushPool []driver.Conn // additional connections for parallel flush
	cfg       Config
	stats     Stats

	dnsBatcher      *batcher[*model.Session]
	httpBatcher     *batcher[*model.Session]
	tlsBatcher      *batcher[*model.Session]
	icmpBatcher     *batcher[*model.Session]
	flowBatcher     *batcher[*model.Flow]
	l2Batcher       *batcher[*model.Flow]
	flowFeatBatcher *batcher[*model.FlowFeature]
	alertBatcher    *batcher[*model.Alert]
	dnsTxBatcher    *batcher[*model.DNSTransaction]
	httpTxBatcher   *batcher[*model.HTTPTransaction]
	segmentBatcher  *batcher[*model.PcapSegment]
	sshBatcher      *batcher[*model.Session]
	syslogBatcher   *batcher[*model.Session]
	netbiosBatcher  *batcher[*model.Session]
}

// New opens a ClickHouse connection pool, verifies it with a Ping, and
// starts one batcher goroutine per table.
//
// On failure to connect, returns an error — caller may fall back to NewNoop.
func New(ctx context.Context, cfg Config) (*ClickHouse, error) {
	if cfg.DSN == "" {
		return nil, fmt.Errorf("store: empty DSN")
	}
	// Fill defaults.
	if cfg.QueueCap <= 0 {
		cfg.QueueCap = DefaultQueueCap
	}
	if cfg.QueueCapHigh <= 0 {
		cfg.QueueCapHigh = DefaultQueueCapHigh
	}
	if cfg.QueueCapNormal <= 0 {
		cfg.QueueCapNormal = DefaultQueueCapNormal
	}
	if cfg.QueueCapLow <= 0 {
		cfg.QueueCapLow = DefaultQueueCapLow
	}
	if cfg.BatchRows <= 0 {
		cfg.BatchRows = DefaultBatchRows
	}
	if cfg.FlushInterval <= 0 {
		cfg.FlushInterval = DefaultFlushInterval
	}
	if cfg.DialTimeout <= 0 {
		cfg.DialTimeout = DefaultDialTimeout
	}
	if cfg.BackpressureTimeout <= 0 {
		cfg.BackpressureTimeout = DefaultBackpressureTimeout
	}
	if cfg.FlushConns <= 0 {
		cfg.FlushConns = DefaultFlushConns
	}
	if cfg.TenantID == "" {
		cfg.TenantID = "default"
	}
	if cfg.ProbeID == "" {
		cfg.ProbeID = "probe-1"
	}

	// Enable adaptive backpressure by default.
	if !cfg.AdaptiveBackpressure && cfg.AdaptiveBackpressure != false {
		cfg.AdaptiveBackpressure = true
	}

	opts, err := clickhouse.ParseDSN(cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("store: parse DSN: %w", err)
	}
	if opts.DialTimeout == 0 {
		opts.DialTimeout = cfg.DialTimeout
	}

	// Open primary connection.
	conn, err := clickhouse.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("store: open: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, cfg.DialTimeout)
	defer cancel()
	if err := conn.Ping(pingCtx); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("store: ping: %w", err)
	}

	// Open additional connections for parallel flushing.
	var flushPool []driver.Conn
	for i := 1; i < cfg.FlushConns; i++ {
		c, err := clickhouse.Open(opts)
		if err != nil {
			// Non-fatal: fewer parallel flushes.
			break
		}
		flushPool = append(flushPool, c)
	}

	ch := &ClickHouse{conn: conn, flushPool: flushPool, cfg: cfg}

	// Helper: pick a connection round-robin so batchers don't all contend
	// on a single connection.
	allConns := append([]driver.Conn{conn}, flushPool...)
	connIdx := 0
	nextConn := func() driver.Conn {
		c := allConns[connIdx%len(allConns)]
		connIdx++
		return c
	}

	// asyncInsertCtx returns a context with async_insert settings when enabled.
	// clickhouse-go/v2 applies settings via context, not via PrepareBatchOption.
	asyncInsertCtx := func(ctx context.Context) context.Context {
		if !cfg.AsyncInsert {
			return ctx
		}
		settings := clickhouse.Settings{
			"async_insert":          1,
			"wait_for_async_insert": 0,
		}
		if cfg.AsyncInsertWait {
			settings["wait_for_async_insert"] = 1
		}
		return clickhouse.Context(ctx, clickhouse.WithSettings(settings))
	}

	// prepareBatch wraps conn.PrepareBatch with async_insert settings via context.
	prepareBatch := func(conn driver.Conn, ctx context.Context, sql string) (driver.Batch, error) {
		return conn.PrepareBatch(asyncInsertCtx(ctx), sql)
	}

	// queueCap returns the queue capacity for a given priority.
	queueCap := func(p Priority) int {
		switch p {
		case PriorityHigh:
			return cfg.QueueCapHigh
		case PriorityNormal:
			return cfg.QueueCapNormal
		default:
			return cfg.QueueCapLow
		}
	}

	// backpressure timeout: high-priority tables get longer wait.
	bpTimeout := func(p Priority) time.Duration {
		switch p {
		case PriorityHigh:
			return cfg.BackpressureTimeout * 2
		case PriorityNormal:
			return cfg.BackpressureTimeout
		default:
			return 0 // low-priority: pure non-blocking, OK to drop
		}
	}

	mkCfg := func(name string, prio Priority) batcherConfig {
		return batcherConfig{
			Name:          name,
			QueueCap:      queueCap(prio),
			MaxRows:       cfg.BatchRows,
			FlushInterval: cfg.FlushInterval,
			PushTimeout:   bpTimeout(prio),
			Priority:      prio,
			Adaptive:      cfg.AdaptiveBackpressure,
		}
	}

	// Create batchers with per-table priority. Each flush function is bound
	// to a round-robin connection for parallel I/O.
	_ = nextConn // suppress unused when FlushConns=1
	ch.dnsBatcher = newBatcher(mkCfg("dns_sessions", PriorityHigh), ch.mkFlushDNS(nextConn(), prepareBatch), &ch.stats)
	ch.alertBatcher = newBatcher(mkCfg("alert_logs", PriorityHigh), ch.mkFlushAlert(nextConn(), prepareBatch), &ch.stats)
	ch.httpBatcher = newBatcher(mkCfg("http_sessions", PriorityNormal), ch.mkFlushHTTP(nextConn(), prepareBatch), &ch.stats)
	ch.tlsBatcher = newBatcher(mkCfg("tls_sessions", PriorityNormal), ch.mkFlushTLS(nextConn(), prepareBatch), &ch.stats)
	ch.icmpBatcher = newBatcher(mkCfg("icmp_sessions", PriorityNormal), ch.mkFlushICMP(nextConn(), prepareBatch), &ch.stats)
	ch.flowBatcher = newBatcher(mkCfg("session_flows", PriorityHigh), ch.mkFlushFlow(nextConn(), prepareBatch), &ch.stats)
	ch.dnsTxBatcher = newBatcher(mkCfg("dns_transactions", PriorityNormal), ch.mkFlushDNSTx(nextConn(), prepareBatch), &ch.stats)
	ch.httpTxBatcher = newBatcher(mkCfg("http_transactions", PriorityNormal), ch.mkFlushHTTPTx(nextConn(), prepareBatch), &ch.stats)
	ch.l2Batcher = newBatcher(mkCfg("l2_frames", PriorityLow), ch.mkFlushL2Frame(nextConn(), prepareBatch), &ch.stats)
	ch.flowFeatBatcher = newBatcher(mkCfg("flow_features", PriorityLow), ch.mkFlushFlowFeature(nextConn(), prepareBatch), &ch.stats)
	ch.segmentBatcher = newBatcher(mkCfg("pcap_segments", PriorityLow), ch.mkFlushSegment(nextConn(), prepareBatch), &ch.stats)
	ch.sshBatcher = newBatcher(mkCfg("ssh_sessions", PriorityNormal), ch.mkFlushSSH(nextConn(), prepareBatch), &ch.stats)
	ch.syslogBatcher = newBatcher(mkCfg("syslog_sessions", PriorityNormal), ch.mkFlushSyslog(nextConn(), prepareBatch), &ch.stats)
	ch.netbiosBatcher = newBatcher(mkCfg("netbios_sessions", PriorityNormal), ch.mkFlushNetBIOS(nextConn(), prepareBatch), &ch.stats)

	// Each batcher loop runs until Close(). We use a fresh background
	// context so Close()'s ctx only governs shutdown deadlines.
	bgCtx := context.Background()
	go ch.dnsBatcher.run(bgCtx)
	go ch.httpBatcher.run(bgCtx)
	go ch.tlsBatcher.run(bgCtx)
	go ch.icmpBatcher.run(bgCtx)
	go ch.flowBatcher.run(bgCtx)
	go ch.l2Batcher.run(bgCtx)
	go ch.flowFeatBatcher.run(bgCtx)
	go ch.alertBatcher.run(bgCtx)
	go ch.dnsTxBatcher.run(bgCtx)
	go ch.httpTxBatcher.run(bgCtx)
	go ch.segmentBatcher.run(bgCtx)
	go ch.sshBatcher.run(bgCtx)
	go ch.syslogBatcher.run(bgCtx)
	go ch.netbiosBatcher.run(bgCtx)

	slog.Info("store: initialized",
		"flush_conns", len(allConns),
		"queue_high", cfg.QueueCapHigh,
		"queue_normal", cfg.QueueCapNormal,
		"queue_low", cfg.QueueCapLow,
		"backpressure", cfg.BackpressureTimeout,
		"async_insert", cfg.AsyncInsert,
		"adaptive_bp", cfg.AdaptiveBackpressure,
	)

	return ch, nil
}

func (c *ClickHouse) Stats() *Stats { return &c.stats }

// Conn returns the underlying ClickHouse connection for custom queries.
// Used by handlers that need to run ad-hoc aggregation queries (e.g. session-index).
func (c *ClickHouse) Conn() driver.Conn { return c.conn }

func (c *ClickHouse) PushDNS(s *model.Session)            { c.dnsBatcher.push(s) }
func (c *ClickHouse) PushHTTP(s *model.Session)           { c.httpBatcher.push(s) }
func (c *ClickHouse) PushTLS(s *model.Session)            { c.tlsBatcher.push(s) }
func (c *ClickHouse) PushICMP(s *model.Session)           { c.icmpBatcher.push(s) }
func (c *ClickHouse) PushFlow(f *model.Flow)              { c.flowBatcher.push(f) }
func (c *ClickHouse) PushL2Frame(f *model.Flow)           { c.l2Batcher.push(f) }
func (c *ClickHouse) PushAlert(a *model.Alert)            { c.alertBatcher.push(a) }
func (c *ClickHouse) PushDNSTx(t *model.DNSTransaction)   { c.dnsTxBatcher.push(t) }
func (c *ClickHouse) PushHTTPTx(t *model.HTTPTransaction) { c.httpTxBatcher.push(t) }
func (c *ClickHouse) PushSegment(s *model.PcapSegment)    { c.segmentBatcher.push(s) }
func (c *ClickHouse) PushSSH(s *model.Session)            { c.sshBatcher.push(s) }
func (c *ClickHouse) PushSyslog(s *model.Session)         { c.syslogBatcher.push(s) }
func (c *ClickHouse) PushNetBIOS(s *model.Session)        { c.netbiosBatcher.push(s) }

// Close drains and flushes all batchers, then closes the connection.
// Best effort: if ctx expires, in-flight rows may be lost.
//
// Each batcher is generic on a different row type so they can't be held in
// a single typed slice; we close them in sequence with a tiny closer helper.
func (c *ClickHouse) Close(ctx context.Context) error {
	var firstErr error
	closers := []func(context.Context) error{
		c.dnsBatcher.close,
		c.httpBatcher.close,
		c.tlsBatcher.close,
		c.icmpBatcher.close,
		c.flowBatcher.close,
		c.l2Batcher.close,
		c.flowFeatBatcher.close,
		c.alertBatcher.close,
		c.dnsTxBatcher.close,
		c.httpTxBatcher.close,
		c.segmentBatcher.close,
		c.sshBatcher.close,
		c.syslogBatcher.close,
		c.netbiosBatcher.close,
	}
	for _, fn := range closers {
		if err := fn(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	// Close all connections (primary + flush pool).
	if err := c.conn.Close(); err != nil && firstErr == nil {
		firstErr = err
	}
	for _, pc := range c.flushPool {
		if err := pc.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// ───── Per-table flush factory methods ────────────────────────────────────
// Each mkFlush* captures a specific driver.Conn so batchers can flush to
// different connections in parallel, avoiding single-conn contention.

func (c *ClickHouse) mkFlushDNS(conn driver.Conn, pb prepareBatchFn) flushFn[*model.Session] {
	return func(ctx context.Context, rows []*model.Session) error {
		batch, err := pb(conn, ctx, "INSERT INTO netsentry.dns_sessions (tenant_id, probe_id, timestamp, src_ip, dst_ip, src_port, dst_port, domain, query_type, response_ip, process_pid, process_name, direction)")
		if err != nil {
			return fmt.Errorf("dns prepare: %w", err)
		}
		for _, s := range rows {
			if err := batch.Append(
				c.cfg.TenantID,
				c.cfg.ProbeID,
				s.Timestamp,
				toIP(s.FiveTuple.SrcIP),
				toIP(s.FiveTuple.DstIP),
				s.FiveTuple.SrcPort,
				s.FiveTuple.DstPort,
				s.Domain,
				s.QueryType,
				toIP(s.ResponseIP),
				s.ProcessPID,
				s.ProcessName,
				s.Direction,
			); err != nil {
				return fmt.Errorf("dns append: %w", err)
			}
		}
		return batch.Send()
	}
}

func (c *ClickHouse) mkFlushHTTP(conn driver.Conn, pb prepareBatchFn) flushFn[*model.Session] {
	return func(ctx context.Context, rows []*model.Session) error {
		batch, err := pb(conn, ctx, "INSERT INTO netsentry.http_sessions (tenant_id, probe_id, timestamp, src_ip, dst_ip, src_port, dst_port, method, host, path, status_code, user_agent, content_type, process_pid, process_name, direction)")
		if err != nil {
			return fmt.Errorf("http prepare: %w", err)
		}
		for _, s := range rows {
			if err := batch.Append(
				c.cfg.TenantID,
				c.cfg.ProbeID,
				s.Timestamp,
				toIP(s.FiveTuple.SrcIP),
				toIP(s.FiveTuple.DstIP),
				s.FiveTuple.SrcPort,
				s.FiveTuple.DstPort,
				s.Method,
				s.Host,
				s.Path,
				uint16(s.StatusCode),
				s.UserAgent,
				s.ContentType,
				s.ProcessPID,
				s.ProcessName,
				s.Direction,
			); err != nil {
				return fmt.Errorf("http append: %w", err)
			}
		}
		return batch.Send()
	}
}

func (c *ClickHouse) mkFlushTLS(conn driver.Conn, pb prepareBatchFn) flushFn[*model.Session] {
	return func(ctx context.Context, rows []*model.Session) error {
		batch, err := pb(conn, ctx, "INSERT INTO netsentry.tls_sessions (tenant_id, probe_id, timestamp, src_ip, dst_ip, src_port, dst_port, sni, ja3_md5, cert_sha1, process_pid, process_name, direction, tls_version, cipher_suite, alpn, ja3s, cert_subject, cert_issuer, cert_not_before, cert_not_after, cert_self_signed, tcp_connect_ms, tls_handshake_ms)")
		if err != nil {
			return fmt.Errorf("tls prepare: %w", err)
		}
		for _, s := range rows {
			if err := batch.Append(
				c.cfg.TenantID,
				c.cfg.ProbeID,
				s.Timestamp,
				toIP(s.FiveTuple.SrcIP),
				toIP(s.FiveTuple.DstIP),
				s.FiveTuple.SrcPort,
				s.FiveTuple.DstPort,
				s.SNI,
				padFixed(strings.ToLower(s.JA3), 32),
				padFixed(strings.ToLower(s.CertSHA1), 40),
				s.ProcessPID,
				s.ProcessName,
				s.Direction,
				s.TLSVersion,
				s.CipherSuite,
				s.ALPN,
				padFixed(strings.ToLower(s.JA3S), 32),
				s.CertSubject,
				s.CertIssuer,
				s.CertNotBefore,
				s.CertNotAfter,
				boolToUInt8(s.CertSelfSigned),
				s.TCPConnectMs,
				s.TLSHandshakeMs,
			); err != nil {
				return fmt.Errorf("tls append: %w", err)
			}
		}
		return batch.Send()
	}
}

func (c *ClickHouse) mkFlushICMP(conn driver.Conn, pb prepareBatchFn) flushFn[*model.Session] {
	return func(ctx context.Context, rows []*model.Session) error {
		batch, err := pb(conn, ctx, "INSERT INTO netsentry.icmp_sessions (tenant_id, probe_id, timestamp, src_ip, dst_ip, icmp_type, icmp_code, icmp_seq, payload_size, process_pid, process_name, direction)")
		if err != nil {
			return fmt.Errorf("icmp prepare: %w", err)
		}
		for _, s := range rows {
			if err := batch.Append(
				c.cfg.TenantID,
				c.cfg.ProbeID,
				s.Timestamp,
				toIP(s.FiveTuple.SrcIP),
				toIP(s.FiveTuple.DstIP),
				s.ICMPType,
				s.ICMPCode,
				s.ICMPSeq,
				uint32(s.PayloadSize),
				s.ProcessPID,
				s.ProcessName,
				s.Direction,
			); err != nil {
				return fmt.Errorf("icmp append: %w", err)
			}
		}
		return batch.Send()
	}
}

// mkFlushFlow creates a flush function for session_flows. Column
// order MUST match the CREATE TABLE in schema/clickhouse.sql.
func (c *ClickHouse) mkFlushFlow(conn driver.Conn, pb prepareBatchFn) flushFn[*model.Flow] {
	return func(ctx context.Context, rows []*model.Flow) error {
		batch, err := pb(conn, ctx, "INSERT INTO netsentry.session_flows (tenant_id, probe_id, timestamp, src_ip, dst_ip, src_port, dst_port, protocol, packet_count, bytes_count, duration_ms, session_type, process_pid, process_name, direction, process_exe, flow_hash, master_proto, app_proto, category, ndpi_risk, ndpi_final, host_server_name, segment_ids)")
		if err != nil {
			return fmt.Errorf("flow prepare: %w", err)
		}
		for _, f := range rows {
			if err := batch.Append(
				c.cfg.TenantID,
				c.cfg.ProbeID,
				f.Timestamp,
				toIP(f.FiveTuple.SrcIP),
				toIP(f.FiveTuple.DstIP),
				f.FiveTuple.SrcPort,
				f.FiveTuple.DstPort,
				f.FiveTuple.Protocol,
				f.PacketCount,
				f.BytesCount,
				f.DurationMs,
				f.SessionType,
				f.ProcessPID,
				f.ProcessName,
				f.Direction,
				f.ProcessExe,
				f.FlowHash,
				f.MasterProto,
				f.AppProto,
				f.Category,
				f.NdpiRisk,
				ndpiFinalInt(f.NdpiFinal),
				f.Host,
				f.SegmentIDs,
			); err != nil {
				return fmt.Errorf("flow append: %w", err)
			}
		}
		return batch.Send()
	}
}

// ipVersionOf derives the IP version (4/6/0) for an l2_frames row from the
// (inner) EtherType, falling back to the parsed IP string. 0 = pure L2.
func ipVersionOf(f *model.Flow) uint8 {
	switch f.EtherType {
	case 0x0800:
		return 4
	case 0x86DD:
		return 6
	}
	switch f.InnerEtherType {
	case 0x0800:
		return 4
	case 0x86DD:
		return 6
	}
	if !f.HasL3 {
		return 0
	}
	if strings.Contains(f.FiveTuple.SrcIP, ":") {
		return 6
	}
	if f.FiveTuple.SrcIP != "" {
		return 4
	}
	return 0
}

func boolU8(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

// mkFlushL2Frame creates a flush function for l2_frames.
// Column order MUST match the CREATE TABLE in schema/clickhouse.sql.
func (c *ClickHouse) mkFlushL2Frame(conn driver.Conn, pb prepareBatchFn) flushFn[*model.Flow] {
	return func(ctx context.Context, rows []*model.Flow) error {
		batch, err := pb(conn, ctx, "INSERT INTO netsentry.l2_frames (tenant_id, probe_id, timestamp, flow_hash, src_mac, dst_mac, ether_type, inner_ether_type, l2_proto, vlan_id, vlan_depth, is_broadcast, is_multicast, has_l3, l3_proto, icmpv6_type, ipv6_ext_mask, ip_version, src_ip, dst_ip, src_port, dst_port, protocol, packet_count, bytes_count, session_type, media)")
		if err != nil {
			return fmt.Errorf("l2_frames prepare: %w", err)
		}
		for _, f := range rows {
			if err := batch.Append(
				c.cfg.TenantID,
				c.cfg.ProbeID,
				f.Timestamp,
				f.FlowHash,
				f.SrcMAC,
				f.DstMAC,
				f.EtherType,
				f.InnerEtherType,
				f.L2Proto,
				f.VlanID,
				f.VlanDepth,
				boolU8(f.IsBroadcast),
				boolU8(f.IsMulticast),
				boolU8(f.HasL3),
				f.L3Proto,
				f.Icmpv6Type,
				f.Ipv6ExtMask,
				ipVersionOf(f),
				toIP(f.FiveTuple.SrcIP),
				toIP(f.FiveTuple.DstIP),
				f.FiveTuple.SrcPort,
				f.FiveTuple.DstPort,
				f.FiveTuple.Protocol,
				f.PacketCount,
				f.BytesCount,
				f.SessionType,
				f.Media,
			); err != nil {
				return fmt.Errorf("l2_frames append: %w", err)
			}
		}
		return batch.Send()
	}
}

func (c *ClickHouse) mkFlushAlert(conn driver.Conn, pb prepareBatchFn) flushFn[*model.Alert] {
	return func(ctx context.Context, rows []*model.Alert) error {
		batch, err := pb(conn, ctx, "INSERT INTO netsentry.alert_logs (tenant_id, probe_id, timestamp, rule_id, rule_name, rule_type, alert_level, src_ip, dst_ip, protocol, domain, url, details, flow_hash)")
		if err != nil {
			return fmt.Errorf("alert prepare: %w", err)
		}
		for _, a := range rows {
			if err := batch.Append(
				c.cfg.TenantID,
				c.cfg.ProbeID,
				a.Timestamp,
				a.RuleID,
				a.RuleName,
				a.RuleType,
				a.AlertLevel,
				toIP(a.FiveTuple.SrcIP),
				toIP(a.FiveTuple.DstIP),
				a.FiveTuple.Protocol,
				a.Domain,
				a.URL,
				a.Details,
				a.FlowHash,
			); err != nil {
				return fmt.Errorf("alert append: %w", err)
			}
		}
		return batch.Send()
	}
}

// mkFlushDNSTx creates a flush function for dns_transactions.
// Column order MUST match the CREATE TABLE in schema/clickhouse.sql.
// Note `response_ts` is the zero value (0001-01-01) for timeouts — CH
// stores it as 1970-01-01 which we treat as the timeout sentinel.
func (c *ClickHouse) mkFlushDNSTx(conn driver.Conn, pb prepareBatchFn) flushFn[*model.DNSTransaction] {
	return func(ctx context.Context, rows []*model.DNSTransaction) error {
		batch, err := pb(conn, ctx, "INSERT INTO netsentry.dns_transactions (tenant_id, probe_id, query_ts, response_ts, latency_ms, client_ip, server_ip, server_port, txid, domain, query_type, rcode, rcode_text, response_ips, timeout, process_pid, process_name, direction)")
		if err != nil {
			return fmt.Errorf("dns_tx prepare: %w", err)
		}
		for _, t := range rows {
			// Convert answer IPs to normalised strings for the Array(String)
			// column. nil-safe: empty slice is fine.
			ips := make([]string, 0, len(t.ResponseIPs))
			for _, s := range t.ResponseIPs {
				ips = append(ips, toIP(s))
			}
			if err := batch.Append(
				c.cfg.TenantID,
				c.cfg.ProbeID,
				t.QueryTimestamp,
				t.ResponseTimestamp,
				float32(t.LatencyMs),
				toIP(t.ClientIP),
				toIP(t.ServerIP),
				t.ServerPort,
				t.TxID,
				t.Domain,
				t.QueryType,
				uint8(t.Rcode),
				t.RcodeText,
				ips,
				ndpiFinalInt(t.Timeout),
				t.ProcessPID,
				t.ProcessName,
				t.Direction,
			); err != nil {
				return fmt.Errorf("dns_tx append: %w", err)
			}
		}
		return batch.Send()
	}
}

func (c *ClickHouse) mkFlushHTTPTx(conn driver.Conn, pb prepareBatchFn) flushFn[*model.HTTPTransaction] {
	return func(ctx context.Context, rows []*model.HTTPTransaction) error {
		batch, err := pb(conn, ctx, "INSERT INTO netsentry.http_transactions (tenant_id, probe_id, request_ts, response_ts, latency_ms, client_ip, server_ip, server_port, method, host, path, user_agent, status_code, response_content_type, request_size, response_size, timeout, process_pid, process_name, direction)")
		if err != nil {
			return fmt.Errorf("http_tx prepare: %w", err)
		}
		for _, t := range rows {
			if err := batch.Append(
				c.cfg.TenantID,
				c.cfg.ProbeID,
				t.RequestTimestamp,
				t.ResponseTimestamp,
				float32(t.LatencyMs),
				toIP(t.ClientIP),
				toIP(t.ServerIP),
				t.ServerPort,
				t.Method,
				t.Host,
				t.Path,
				t.UserAgent,
				uint16(t.StatusCode),
				t.ResponseContentType,
				uint32(t.RequestSize),
				uint32(t.ResponseSize),
				ndpiFinalInt(t.Timeout),
				t.ProcessPID,
				t.ProcessName,
				t.Direction,
			); err != nil {
				return fmt.Errorf("http_tx append: %w", err)
			}
		}
		return batch.Send()
	}
}

func (c *ClickHouse) mkFlushSegment(conn driver.Conn, pb prepareBatchFn) flushFn[*model.PcapSegment] {
	return func(ctx context.Context, rows []*model.PcapSegment) error {
		batch, err := pb(conn, ctx, "INSERT INTO netsentry.pcap_segments (tenant_id, probe_id, segment_id, name, store_node, path, worker_id, ts_start, ts_end, bytes, packets, sealed_at, zeek_done, flowfeat_done)")
		if err != nil {
			return fmt.Errorf("segment prepare: %w", err)
		}
		for _, s := range rows {
			if err := batch.Append(
				c.cfg.TenantID,
				c.cfg.ProbeID,
				s.SegmentID,
				s.Name,
				s.StoreNode,
				s.Path,
				s.WorkerID,
				s.TsStart,
				s.TsEnd,
				s.Bytes,
				s.Packets,
				s.SealedAt,
				uint8(0), // zeek_done
				uint8(0), // flowfeat_done
			); err != nil {
				return fmt.Errorf("segment append: %w", err)
			}
		}
		return batch.Send()
	}
}

// ───── Helpers ────────────────────────────────────────────────────────────

// toIP normalises an IP string for ClickHouse String columns.
// Empty/invalid → "::".
func toIP(s string) string {
	if s == "" {
		return "::"
	}
	ip := net.ParseIP(s)
	if ip == nil {
		return "::"
	}
	return ip.String()
}

// padFixed pads/truncates s to exactly n bytes. Used for FixedString
// columns (ja3_md5, cert_sha1). ClickHouse rejects rows whose value length
// doesn't match the declared FixedString size.
func padFixed(s string, n int) string {
	if len(s) == n {
		return s
	}
	if len(s) > n {
		return s[:n]
	}
	// Pad with zeros (left-aligned). For empty values this means "no data".
	var b strings.Builder
	b.Grow(n)
	b.WriteString(s)
	for i := len(s); i < n; i++ {
		b.WriteByte('0')
	}
	return b.String()
}

// boolToUInt8 converts a bool to uint8 (0/1) for ClickHouse UInt8 columns.
func boolToUInt8(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

// RawQuery executes a read-only SQL query and returns column names + rows as
// []map[string]any. It enforces a row limit (maxRows) and rejects non-SELECT
// statements. Designed for the LLM agent's query_clickhouse tool.
func (c *ClickHouse) RawQuery(ctx context.Context, sql string, maxRows int) ([]map[string]any, error) {
	// Safety: only SELECT allowed
	trimmed := strings.TrimSpace(sql)
	upper := strings.ToUpper(trimmed)
	if !strings.HasPrefix(upper, "SELECT") &&
		!strings.HasPrefix(upper, "WITH") &&
		!strings.HasPrefix(upper, "SHOW") &&
		!strings.HasPrefix(upper, "DESCRIBE") &&
		!strings.HasPrefix(upper, "DESC ") {
		return nil, fmt.Errorf("只允许 SELECT/WITH/SHOW/DESCRIBE 语句")
	}
	// Block dangerous keywords anywhere in the query
	for _, kw := range []string{"INSERT", "ALTER", "DROP", "CREATE", "TRUNCATE", "DELETE", "RENAME", "ATTACH", "DETACH", "SYSTEM", "GRANT", "REVOKE"} {
		if strings.Contains(upper, kw) {
			return nil, fmt.Errorf("SQL 包含禁止的关键字: %s", kw)
		}
	}

	if maxRows <= 0 || maxRows > 200 {
		maxRows = 200
	}

	rows, err := c.conn.Query(ctx, trimmed)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()

	cols := rows.Columns()
	colTypes := rows.ColumnTypes()

	var result []map[string]any
	for rows.Next() && len(result) < maxRows {
		// Create a slice of pointers for Scan
		vals := make([]any, len(cols))
		for i, ct := range colTypes {
			vals[i] = reflect.New(ct.ScanType()).Interface()
		}
		if err := rows.Scan(vals...); err != nil {
			return result, fmt.Errorf("scan: %w", err)
		}
		row := make(map[string]any, len(cols))
		for i, col := range cols {
			row[col] = reflect.ValueOf(vals[i]).Elem().Interface()
		}
		result = append(result, row)
	}
	return result, nil
}

// ───── SSH / Syslog / NetBIOS flush methods ───────────────────────────────

func (c *ClickHouse) mkFlushSSH(conn driver.Conn, pb prepareBatchFn) flushFn[*model.Session] {
	return func(ctx context.Context, rows []*model.Session) error {
		batch, err := pb(conn, ctx, "INSERT INTO netsentry.ssh_sessions (tenant_id, probe_id, timestamp, src_ip, dst_ip, src_port, dst_port, client_banner, server_banner, auth_method, auth_result, client_version, server_version, process_pid, process_name, direction)")
		if err != nil {
			return fmt.Errorf("ssh prepare: %w", err)
		}
		for _, s := range rows {
			if err := batch.Append(
				c.cfg.TenantID,
				c.cfg.ProbeID,
				s.Timestamp,
				toIP(s.FiveTuple.SrcIP),
				toIP(s.FiveTuple.DstIP),
				s.FiveTuple.SrcPort,
				s.FiveTuple.DstPort,
				s.SSHClientBanner,
				s.SSHServerBanner,
				s.SSHAuthMethod,
				s.AuthResult,
				s.SSHClientVersion,
				s.SSHServerVersion,
				s.ProcessPID,
				s.ProcessName,
				s.Direction,
			); err != nil {
				return fmt.Errorf("ssh append: %w", err)
			}
		}
		return batch.Send()
	}
}

func (c *ClickHouse) mkFlushSyslog(conn driver.Conn, pb prepareBatchFn) flushFn[*model.Session] {
	return func(ctx context.Context, rows []*model.Session) error {
		batch, err := pb(conn, ctx, "INSERT INTO netsentry.syslog_sessions (tenant_id, probe_id, timestamp, src_ip, dst_ip, src_port, dst_port, facility, severity, hostname, tag, message, process_pid, process_name, direction)")
		if err != nil {
			return fmt.Errorf("syslog prepare: %w", err)
		}
		for _, s := range rows {
			if err := batch.Append(
				c.cfg.TenantID,
				c.cfg.ProbeID,
				s.Timestamp,
				toIP(s.FiveTuple.SrcIP),
				toIP(s.FiveTuple.DstIP),
				s.FiveTuple.SrcPort,
				s.FiveTuple.DstPort,
				s.SyslogFacility,
				s.SyslogSeverity,
				s.SyslogHostname,
				s.SyslogTag,
				s.SyslogMessage,
				s.ProcessPID,
				s.ProcessName,
				s.Direction,
			); err != nil {
				return fmt.Errorf("syslog append: %w", err)
			}
		}
		return batch.Send()
	}
}

func (c *ClickHouse) mkFlushNetBIOS(conn driver.Conn, pb prepareBatchFn) flushFn[*model.Session] {
	return func(ctx context.Context, rows []*model.Session) error {
		batch, err := pb(conn, ctx, "INSERT INTO netsentry.netbios_sessions (tenant_id, probe_id, timestamp, src_ip, dst_ip, src_port, dst_port, protocol, nbns_name, nbns_type, service_type, operation, resource, status, process_pid, process_name, direction)")
		if err != nil {
			return fmt.Errorf("netbios prepare: %w", err)
		}
		for _, s := range rows {
			if err := batch.Append(
				c.cfg.TenantID,
				c.cfg.ProbeID,
				s.Timestamp,
				toIP(s.FiveTuple.SrcIP),
				toIP(s.FiveTuple.DstIP),
				s.FiveTuple.SrcPort,
				s.FiveTuple.DstPort,
				s.FiveTuple.Protocol,
				s.NBNSName,
				s.NBNSType,
				s.NBNSService,
				s.NBNSOperation,
				s.NBNSResource,
				s.NBNSStatus,
				s.ProcessPID,
				s.ProcessName,
				s.Direction,
			); err != nil {
				return fmt.Errorf("netbios append: %w", err)
			}
		}
		return batch.Send()
	}
}
