// End-to-end integration test against a real ClickHouse instance.
//
// Skipped unless the env var NETSENTRY_TEST_CH_DSN is set, e.g.:
//
//   NETSENTRY_TEST_CH_DSN=clickhouse://default:@127.0.0.1:9000/netsentry \
//     go test -count=1 -run Integration ./internal/store/tests
//
// Pre-req: schema/clickhouse.sql applied on the target DB.
//
// What we verify:
//   - Push for all 4 session types persists rows
//   - Stats counters match what we pushed
//   - Close flushes pending rows synchronously
//   - SELECT count(*) on each table returns the expected row count
//   - SELECT a known-unique row recovers the SNI / domain / etc.

package store_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"

	"netsentry/probe/agent/internal/store"
	"netsentry/probe/agent/pkg/model"
)

func chDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("NETSENTRY_TEST_CH_DSN")
	if dsn == "" {
		t.Skip("NETSENTRY_TEST_CH_DSN not set — skipping ClickHouse integration test")
	}
	return dsn
}

func TestIntegration_RoundTrip(t *testing.T) {
	dsn := chDSN(t)
	ctx := context.Background()

	// Use a unique tenant per run so we can SELECT exactly our rows.
	tenant := fmt.Sprintf("test-%d", time.Now().UnixNano())
	probe := "probe-test"

	st, err := store.New(ctx, store.Config{
		DSN: dsn, TenantID: tenant, ProbeID: probe,
		BatchRows:     2,
		FlushInterval: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}

	// Push one of each type.
	now := time.Now().UTC().Truncate(time.Millisecond)
	st.PushDNS(&model.Session{
		Timestamp: now,
		FiveTuple: model.FiveTuple{SrcIP: "10.0.0.1", DstIP: "8.8.8.8", SrcPort: 12345, DstPort: 53, Protocol: "UDP"},
		Domain:    "test.example.com", QueryType: "A", ResponseIP: "93.184.216.34",
		ProcessPID: 1234, ProcessName: "curl",
	})
	st.PushHTTP(&model.Session{
		Timestamp: now,
		FiveTuple: model.FiveTuple{SrcIP: "10.0.0.1", DstIP: "1.1.1.1", SrcPort: 50000, DstPort: 80, Protocol: "TCP"},
		Method:    "GET", Host: "test.example.com", Path: "/foo", StatusCode: 200,
		UserAgent: "curl/8", ContentType: "text/html",
		ProcessPID: 1234, ProcessName: "curl",
	})
	st.PushTLS(&model.Session{
		Timestamp: now,
		FiveTuple: model.FiveTuple{SrcIP: "10.0.0.1", DstIP: "8.8.4.4", SrcPort: 50001, DstPort: 443, Protocol: "TCP"},
		SNI:       "secure.example.com",
		JA3:       "abcdef0123456789abcdef0123456789",
		CertSHA1:  "0123456789abcdef0123456789abcdef01234567",
	})
	st.PushICMP(&model.Session{
		Timestamp: now,
		FiveTuple: model.FiveTuple{SrcIP: "10.0.0.1", DstIP: "8.8.8.8", Protocol: "ICMP"},
		ICMPType:  8, ICMPCode: 0, ICMPSeq: 42, PayloadSize: 64,
	})

	// Close to force flush.
	closeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	if err := st.Close(closeCtx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	cancel()

	stats := st.Stats()
	if p := stats.LastErrMsg.Load(); p != nil && *p != "" {
		t.Logf("LastErrMsg: %s", *p)
	}
	if got := stats.Pushed.Load(); got != 4 {
		t.Errorf("Pushed=%d want 4", got)
	}
	if got := stats.Inserted.Load(); got != 4 {
		t.Errorf("Inserted=%d want 4", got)
	}
	if got := stats.BatchFail.Load(); got != 0 {
		t.Errorf("BatchFail=%d want 0", got)
	}

	// Verify via SELECT.
	opts, _ := clickhouse.ParseDSN(dsn)
	conn, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatalf("verify open: %v", err)
	}
	defer conn.Close()

	type tableExpect struct {
		table  string
		want   uint64
		col    string // a column to recover
		expect string
	}
	tables := []tableExpect{
		{"dns_sessions", 1, "domain", "test.example.com"},
		{"http_sessions", 1, "host", "test.example.com"},
		{"tls_sessions", 1, "sni", "secure.example.com"},
		{"icmp_sessions", 1, "toString(icmp_seq)", "42"},
	}
	for _, tc := range tables {
		var n uint64
		row := conn.QueryRow(ctx,
			fmt.Sprintf("SELECT count(*) FROM netsentry.%s WHERE tenant_id = ?", tc.table),
			tenant)
		if err := row.Scan(&n); err != nil {
			t.Errorf("count %s: %v", tc.table, err)
			continue
		}
		if n != tc.want {
			t.Errorf("%s row count=%d want %d", tc.table, n, tc.want)
		}
		var got string
		row = conn.QueryRow(ctx,
			fmt.Sprintf("SELECT %s FROM netsentry.%s WHERE tenant_id = ? LIMIT 1", tc.col, tc.table),
			tenant)
		if err := row.Scan(&got); err != nil {
			t.Errorf("scan %s.%s: %v", tc.table, tc.col, err)
			continue
		}
		if got != tc.expect {
			t.Errorf("%s.%s=%q want %q", tc.table, tc.col, got, tc.expect)
		}
	}

	// Cleanup our test rows so the database stays clean for subsequent runs.
	for _, tc := range tables {
		_ = conn.Exec(ctx,
			fmt.Sprintf("ALTER TABLE netsentry.%s DELETE WHERE tenant_id = ?", tc.table),
			tenant)
	}
}

// TestIntegration_FlowAndAlert exercises the M1 nDPI persistence path:
// PushFlow → session_flows and PushAlert → alert_logs.
func TestIntegration_FlowAndAlert(t *testing.T) {
	dsn := chDSN(t)
	ctx := context.Background()
	tenant := fmt.Sprintf("test-flowalert-%d", time.Now().UnixNano())

	st, err := store.New(ctx, store.Config{
		DSN: dsn, TenantID: tenant, ProbeID: "probe-flowalert",
		BatchRows:     2,
		FlushInterval: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Millisecond)
	st.PushFlow(&model.Flow{
		Timestamp:   now,
		FiveTuple:   model.FiveTuple{SrcIP: "10.0.0.1", DstIP: "1.2.3.4", SrcPort: 50000, DstPort: 443, Protocol: "TCP"},
		FlowHash:    0xDEADBEEF,
		PacketCount: 42,
		BytesCount:  84_000,
		DurationMs:  1500,
		SessionType: "TLS",
		MasterProto: "TLS",
		AppProto:    "YOUTUBE",
		Category:    "MEDIA",
		NdpiRisk:    0,
		NdpiFinal:   true,
	})
	st.PushAlert(&model.Alert{
		Timestamp:  now,
		RuleID:     1006,
		RuleName:   "ndpi.tls.self_signed_certificate",
		RuleType:   "ndpi",
		AlertLevel: "warning",
		FiveTuple:  model.FiveTuple{SrcIP: "10.0.0.1", DstIP: "1.2.3.4", Protocol: "TCP"},
		FlowHash:   0xDEADBEEF,
		Details:    "self-signed cert observed",
	})

	closeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	if err := st.Close(closeCtx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	cancel()

	opts, _ := clickhouse.ParseDSN(dsn)
	conn, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatalf("verify open: %v", err)
	}
	defer conn.Close()

	// session_flows
	var (
		master string
		app    string
		cat    string
		final  uint8
		pkts   uint64
	)
	row := conn.QueryRow(ctx,
		"SELECT master_proto, app_proto, category, ndpi_final, packet_count FROM netsentry.session_flows WHERE tenant_id = ? LIMIT 1",
		tenant)
	if err := row.Scan(&master, &app, &cat, &final, &pkts); err != nil {
		t.Fatalf("scan session_flows: %v", err)
	}
	if master != "TLS" || app != "YOUTUBE" || cat != "MEDIA" || final != 1 || pkts != 42 {
		t.Errorf("session_flows row wrong: master=%q app=%q cat=%q final=%d pkts=%d",
			master, app, cat, final, pkts)
	}

	// alert_logs
	var (
		ruleID   uint64
		ruleName string
		level    string
	)
	row = conn.QueryRow(ctx,
		"SELECT rule_id, rule_name, alert_level FROM netsentry.alert_logs WHERE tenant_id = ? LIMIT 1",
		tenant)
	if err := row.Scan(&ruleID, &ruleName, &level); err != nil {
		t.Fatalf("scan alert_logs: %v", err)
	}
	if ruleID != 1006 || ruleName != "ndpi.tls.self_signed_certificate" || level != "warning" {
		t.Errorf("alert_logs row wrong: id=%d name=%q level=%q", ruleID, ruleName, level)
	}

	// cleanup
	_ = conn.Exec(ctx, "ALTER TABLE netsentry.session_flows DELETE WHERE tenant_id = ?", tenant)
	_ = conn.Exec(ctx, "ALTER TABLE netsentry.alert_logs DELETE WHERE tenant_id = ?", tenant)
}

func TestIntegration_HighVolumeBatching(t *testing.T) {
	dsn := chDSN(t)
	ctx := context.Background()
	tenant := fmt.Sprintf("test-bulk-%d", time.Now().UnixNano())

	st, err := store.New(ctx, store.Config{
		DSN: dsn, TenantID: tenant, ProbeID: "probe-bulk",
		QueueCap:      16384, // big enough to absorb the burst without drops
		BatchRows:     500,
		FlushInterval: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}

	const total = 5000
	now := time.Now().UTC().Truncate(time.Millisecond)
	for i := 0; i < total; i++ {
		st.PushDNS(&model.Session{
			Timestamp: now,
			FiveTuple: model.FiveTuple{SrcIP: "10.0.0.1", DstIP: "8.8.8.8", SrcPort: uint16(i & 0xffff), DstPort: 53, Protocol: "UDP"},
			Domain:    fmt.Sprintf("host-%d.example.com", i),
			QueryType: "A",
		})
	}

	closeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	if err := st.Close(closeCtx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	cancel()

	if got := st.Stats().Inserted.Load(); int(got) != total {
		t.Errorf("Inserted=%d want %d (Dropped=%d BatchFail=%d)",
			got, total, st.Stats().Dropped.Load(), st.Stats().BatchFail.Load())
	}

	// Verify in DB.
	opts, _ := clickhouse.ParseDSN(dsn)
	conn, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	defer conn.Close()
	var n uint64
	if err := conn.QueryRow(ctx,
		"SELECT count(*) FROM netsentry.dns_sessions WHERE tenant_id = ?", tenant).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	if int(n) != total {
		t.Errorf("DB count=%d want %d", n, total)
	}
	_ = conn.Exec(ctx, "ALTER TABLE netsentry.dns_sessions DELETE WHERE tenant_id = ?", tenant)
}
