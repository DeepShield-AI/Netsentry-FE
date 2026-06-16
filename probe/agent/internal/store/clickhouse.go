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
	"net"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"siteguard/probe/agent/pkg/model"
)

// ndpiFinalInt converts the NdpiFinal boolean to the UInt8 column value.
func ndpiFinalInt(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

// Config configures a ClickHouse-backed Store.
type Config struct {
	// DSN is parsed by clickhouse-go/v2. Examples:
	//   "clickhouse://default:@127.0.0.1:9000/siteguard"
	//   "clickhouse://user:pass@host:9000/siteguard?dial_timeout=2s"
	DSN string

	// TenantID and ProbeID are stamped into every row. These are part of
	// every table's PARTITION BY / ORDER BY in the schema.
	TenantID string
	ProbeID  string

	// Tunables (zero values fall back to defaults).
	QueueCap      int           // per-table buffered channel size, default 4096
	BatchRows     int           // flush at this many rows, default 5000
	FlushInterval time.Duration // flush after this much time, default 1s
	DialTimeout   time.Duration // initial connection timeout, default 5s
}

const (
	DefaultQueueCap      = 4096
	DefaultBatchRows     = 5000
	DefaultFlushInterval = 1 * time.Second
	DefaultDialTimeout   = 5 * time.Second
)

// ClickHouse is the production Store implementation. It owns a connection
// pool and one batcher goroutine per table.
type ClickHouse struct {
	conn  driver.Conn
	cfg   Config
	stats Stats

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
}

// New opens a ClickHouse connection pool, verifies it with a Ping, and
// starts one batcher goroutine per table.
//
// On failure to connect, returns an error — caller may fall back to NewNoop.
func New(ctx context.Context, cfg Config) (*ClickHouse, error) {
	if cfg.DSN == "" {
		return nil, fmt.Errorf("store: empty DSN")
	}
	if cfg.QueueCap <= 0 {
		cfg.QueueCap = DefaultQueueCap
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
	if cfg.TenantID == "" {
		cfg.TenantID = "default"
	}
	if cfg.ProbeID == "" {
		cfg.ProbeID = "probe-1"
	}

	opts, err := clickhouse.ParseDSN(cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("store: parse DSN: %w", err)
	}
	if opts.DialTimeout == 0 {
		opts.DialTimeout = cfg.DialTimeout
	}
	// Keep client compression off — these batches are small enough that
	// compression CPU > network savings on localhost.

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

	ch := &ClickHouse{conn: conn, cfg: cfg}
	ch.dnsBatcher = newBatcher[*model.Session]("dns_sessions", cfg.QueueCap, cfg.BatchRows, cfg.FlushInterval, ch.flushDNS, &ch.stats)
	ch.httpBatcher = newBatcher[*model.Session]("http_sessions", cfg.QueueCap, cfg.BatchRows, cfg.FlushInterval, ch.flushHTTP, &ch.stats)
	ch.tlsBatcher = newBatcher[*model.Session]("tls_sessions", cfg.QueueCap, cfg.BatchRows, cfg.FlushInterval, ch.flushTLS, &ch.stats)
	ch.icmpBatcher = newBatcher[*model.Session]("icmp_sessions", cfg.QueueCap, cfg.BatchRows, cfg.FlushInterval, ch.flushICMP, &ch.stats)
	ch.flowBatcher = newBatcher[*model.Flow]("session_flows", cfg.QueueCap, cfg.BatchRows, cfg.FlushInterval, ch.flushFlow, &ch.stats)
	ch.l2Batcher = newBatcher[*model.Flow]("l2_frames", cfg.QueueCap, cfg.BatchRows, cfg.FlushInterval, ch.flushL2Frame, &ch.stats)
	ch.flowFeatBatcher = newBatcher[*model.FlowFeature]("flow_features", cfg.QueueCap, cfg.BatchRows, cfg.FlushInterval, ch.flushFlowFeature, &ch.stats)
	ch.alertBatcher = newBatcher[*model.Alert]("alert_logs", cfg.QueueCap, cfg.BatchRows, cfg.FlushInterval, ch.flushAlert, &ch.stats)
	ch.dnsTxBatcher = newBatcher[*model.DNSTransaction]("dns_transactions", cfg.QueueCap, cfg.BatchRows, cfg.FlushInterval, ch.flushDNSTx, &ch.stats)
	ch.httpTxBatcher = newBatcher[*model.HTTPTransaction]("http_transactions", cfg.QueueCap, cfg.BatchRows, cfg.FlushInterval, ch.flushHTTPTx, &ch.stats)
	ch.segmentBatcher = newBatcher[*model.PcapSegment]("pcap_segments", cfg.QueueCap, cfg.BatchRows, cfg.FlushInterval, ch.flushSegment, &ch.stats)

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
	}
	for _, fn := range closers {
		if err := fn(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if err := c.conn.Close(); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// ───── Per-table flush functions ─────────────────────────────────────────

func (c *ClickHouse) flushDNS(ctx context.Context, rows []*model.Session) error {
	batch, err := c.conn.PrepareBatch(ctx, "INSERT INTO siteguard.dns_sessions")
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

func (c *ClickHouse) flushHTTP(ctx context.Context, rows []*model.Session) error {
	batch, err := c.conn.PrepareBatch(ctx, "INSERT INTO siteguard.http_sessions")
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

func (c *ClickHouse) flushTLS(ctx context.Context, rows []*model.Session) error {
	batch, err := c.conn.PrepareBatch(ctx, "INSERT INTO siteguard.tls_sessions")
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
		); err != nil {
			return fmt.Errorf("tls append: %w", err)
		}
	}
	return batch.Send()
}

func (c *ClickHouse) flushICMP(ctx context.Context, rows []*model.Session) error {
	batch, err := c.conn.PrepareBatch(ctx, "INSERT INTO siteguard.icmp_sessions")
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

// flushFlow writes a batch of *model.Flow into session_flows. Column
// order MUST match the CREATE TABLE in schema/clickhouse.sql.
func (c *ClickHouse) flushFlow(ctx context.Context, rows []*model.Flow) error {
	batch, err := c.conn.PrepareBatch(ctx, "INSERT INTO siteguard.session_flows")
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
		); err != nil {
			return fmt.Errorf("flow append: %w", err)
		}
	}
	return batch.Send()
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

// flushL2Frame writes a batch of link-layer frame rows into l2_frames.
// Column order MUST match the CREATE TABLE in schema/clickhouse.sql.
func (c *ClickHouse) flushL2Frame(ctx context.Context, rows []*model.Flow) error {
	batch, err := c.conn.PrepareBatch(ctx, "INSERT INTO siteguard.l2_frames")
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

// flushAlert writes a batch of *model.Alert into alert_logs.
func (c *ClickHouse) flushAlert(ctx context.Context, rows []*model.Alert) error {
	batch, err := c.conn.PrepareBatch(ctx, "INSERT INTO siteguard.alert_logs")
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

// flushDNSTx writes a batch of *model.DNSTransaction into dns_transactions.
// Column order MUST match the CREATE TABLE in schema/clickhouse.sql.
// Note `response_ts` is the zero value (0001-01-01) for timeouts — CH
// stores it as 1970-01-01 which we treat as the timeout sentinel.
func (c *ClickHouse) flushDNSTx(ctx context.Context, rows []*model.DNSTransaction) error {
	batch, err := c.conn.PrepareBatch(ctx, "INSERT INTO siteguard.dns_transactions")
	if err != nil {
		return fmt.Errorf("dns_tx prepare: %w", err)
	}
	for _, t := range rows {
		// Convert []string answer IPs to []net.IP for the Array(IPv6)
		// column. nil-safe: empty slice is fine.
		ips := make([]net.IP, 0, len(t.ResponseIPs))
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

// flushHTTPTx writes a batch of *model.HTTPTransaction into http_transactions.
func (c *ClickHouse) flushHTTPTx(ctx context.Context, rows []*model.HTTPTransaction) error {
	batch, err := c.conn.PrepareBatch(ctx, "INSERT INTO siteguard.http_transactions")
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

// flushSegment writes a batch of *model.PcapSegment into pcap_segments.
func (c *ClickHouse) flushSegment(ctx context.Context, rows []*model.PcapSegment) error {
	batch, err := c.conn.PrepareBatch(ctx, "INSERT INTO siteguard.pcap_segments")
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

// ───── Helpers ────────────────────────────────────────────────────────────

// toIP parses a string IP (v4 or v6) into a net.IP. ClickHouse-go's IPv6
// column accepts net.IP directly. Empty/invalid strings → ::.
func toIP(s string) net.IP {
	if s == "" {
		return net.IPv6zero
	}
	ip := net.ParseIP(s)
	if ip == nil {
		return net.IPv6zero
	}
	return ip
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
