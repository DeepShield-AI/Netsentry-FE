package analysis

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// Schema DDL for the analysis engine's ClickHouse tables.
const (
	DDLSecurityEvents = `
CREATE TABLE IF NOT EXISTS netsentry.security_events (
    tenant_id        LowCardinality(String),
    probe_id         LowCardinality(String),
    timestamp        DateTime,
    event_type       LowCardinality(String),
    severity         LowCardinality(String),
    src_ip           String,
    dst_ip           String DEFAULT '',
    domain           String DEFAULT '',
    port             UInt16 DEFAULT 0,
    score            Float32,
    details          String DEFAULT '',
    kill_chain       LowCardinality(String) DEFAULT ''
) ENGINE = MergeTree
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, timestamp, event_type)
TTL timestamp + INTERVAL 90 DAY`

	DDLDomainRiskScores = `
CREATE TABLE IF NOT EXISTS netsentry.domain_risk_scores (
    tenant_id        LowCardinality(String),
    probe_id         LowCardinality(String),
    timestamp        DateTime,
    domain           String,
    risk_score       Float32,
    dga_score        Float32,
    ioc_matched      UInt8,
    client_count     UInt32,
    query_count      UInt32,
    factors          String DEFAULT ''
) ENGINE = ReplacingMergeTree(timestamp)
PARTITION BY (tenant_id, toYYYYMM(timestamp))
ORDER BY (tenant_id, probe_id, domain)`

	DDLIncidentChains = `
CREATE TABLE IF NOT EXISTS netsentry.incident_chains (
    tenant_id        LowCardinality(String),
    probe_id         LowCardinality(String),
    incident_id      UInt64,
    created_at       DateTime64(3),
    updated_at       DateTime64(3),
    severity         LowCardinality(String),
    score            Float32,
    kill_chain_stages Array(String),
    involved_src_ips  Array(String),
    involved_dst_ips  Array(String),
    involved_domains  Array(String),
    alert_ids         Array(UInt64),
    summary           String
) ENGINE = ReplacingMergeTree(updated_at)
PARTITION BY (tenant_id, toYYYYMM(created_at))
ORDER BY (tenant_id, probe_id, incident_id)`

	DDLSecurityDailyStats = `
CREATE TABLE IF NOT EXISTS netsentry.security_daily_stats (
    tenant_id        LowCardinality(String),
    probe_id         LowCardinality(String),
    date             Date,
    total_flows      UInt64,
    total_bytes      UInt64,
    unique_src_ips   UInt32,
    unique_dst_ips   UInt32,
    alert_info       UInt32,
    alert_warning    UInt32,
    alert_critical   UInt32,
    ioc_hit_count    UInt32,
    suricata_count   UInt32,
    top_src_ips      Array(String),
    top_dst_ips      Array(String),
    top_domains      Array(String),
    risk_score       Float32
) ENGINE = ReplacingMergeTree
PARTITION BY (tenant_id, toYYYYMM(date))
ORDER BY (tenant_id, probe_id, date)`
)

// EnsureTables creates all analysis-related ClickHouse tables if they don't exist.
func EnsureTables(ctx context.Context, conn driver.Conn) error {
	ddls := []string{DDLSecurityEvents, DDLDomainRiskScores, DDLIncidentChains, DDLSecurityDailyStats}
	for _, ddl := range ddls {
		if err := conn.Exec(ctx, ddl); err != nil {
			return fmt.Errorf("analysis.EnsureTables: %w", err)
		}
	}
	slog.Info("analysis: ClickHouse tables ensured (4 tables)")
	return nil
}

// ─── Batch flush functions ────────────────────────────────────────────────────

// FlushSecurityEvents batch-inserts security events.
func FlushSecurityEvents(ctx context.Context, conn driver.Conn, events []*SecurityEvent) error {
	if len(events) == 0 {
		return nil
	}
	batch, err := conn.PrepareBatch(ctx, `INSERT INTO netsentry.security_events
		(tenant_id, probe_id, timestamp, event_type, severity, src_ip, dst_ip, domain, port, score, details, kill_chain)`)
	if err != nil {
		return fmt.Errorf("prepare security_events batch: %w", err)
	}
	for _, e := range events {
		if err := batch.Append(
			e.TenantID, e.ProbeID, e.Timestamp,
			e.EventType, e.Severity, e.SrcIP, e.DstIP,
			e.Domain, e.Port, e.Score, e.Details, e.KillChain,
		); err != nil {
			return fmt.Errorf("append security_events: %w", err)
		}
	}
	return batch.Send()
}

// FlushDomainRiskScores batch-inserts domain risk scores.
func FlushDomainRiskScores(ctx context.Context, conn driver.Conn, scores []*DomainRiskScore) error {
	if len(scores) == 0 {
		return nil
	}
	batch, err := conn.PrepareBatch(ctx, `INSERT INTO netsentry.domain_risk_scores
		(tenant_id, probe_id, timestamp, domain, risk_score, dga_score, ioc_matched, client_count, query_count, factors)`)
	if err != nil {
		return fmt.Errorf("prepare domain_risk_scores batch: %w", err)
	}
	for _, s := range scores {
		if err := batch.Append(
			s.TenantID, s.ProbeID, s.Timestamp,
			s.Domain, s.RiskScore, s.DGAScore, s.IOCMatched,
			s.ClientCount, s.QueryCount, s.Factors,
		); err != nil {
			return fmt.Errorf("append domain_risk_scores: %w", err)
		}
	}
	return batch.Send()
}

// FlushIncidentChains batch-inserts incident chains.
func FlushIncidentChains(ctx context.Context, conn driver.Conn, chains []*IncidentChain) error {
	if len(chains) == 0 {
		return nil
	}
	batch, err := conn.PrepareBatch(ctx, `INSERT INTO netsentry.incident_chains
		(tenant_id, probe_id, incident_id, created_at, updated_at, severity, score,
		 kill_chain_stages, involved_src_ips, involved_dst_ips, involved_domains, alert_ids, summary)`)
	if err != nil {
		return fmt.Errorf("prepare incident_chains batch: %w", err)
	}
	for _, c := range chains {
		if err := batch.Append(
			c.TenantID, c.ProbeID, c.IncidentID,
			c.CreatedAt, c.UpdatedAt, c.Severity, c.Score,
			c.KillChainStages, c.InvolvedSrcIPs, c.InvolvedDstIPs,
			c.InvolvedDomains, c.AlertIDs, c.Summary,
		); err != nil {
			return fmt.Errorf("append incident_chains: %w", err)
		}
	}
	return batch.Send()
}

// FlushDailyStats batch-inserts daily security stats.
func FlushDailyStats(ctx context.Context, conn driver.Conn, stats []*DailyStats) error {
	if len(stats) == 0 {
		return nil
	}
	batch, err := conn.PrepareBatch(ctx, `INSERT INTO netsentry.security_daily_stats
		(tenant_id, probe_id, date, total_flows, total_bytes, unique_src_ips, unique_dst_ips,
		 alert_info, alert_warning, alert_critical, ioc_hit_count, suricata_count,
		 top_src_ips, top_dst_ips, top_domains, risk_score)`)
	if err != nil {
		return fmt.Errorf("prepare security_daily_stats batch: %w", err)
	}
	for _, s := range stats {
		if err := batch.Append(
			s.TenantID, s.ProbeID, s.Date,
			s.TotalFlows, s.TotalBytes, s.UniqueSrcIPs, s.UniqueDstIPs,
			s.AlertInfo, s.AlertWarning, s.AlertCrit,
			s.IOCHitCount, s.SuricataCount,
			s.TopSrcIPs, s.TopDstIPs, s.TopDomains, s.RiskScore,
		); err != nil {
			return fmt.Errorf("append security_daily_stats: %w", err)
		}
	}
	return batch.Send()
}
