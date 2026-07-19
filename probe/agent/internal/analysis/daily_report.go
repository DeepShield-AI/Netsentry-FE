package analysis

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// DailyReportGenerator produces per-day security posture summaries.
type DailyReportGenerator struct {
	cfg  DailyReportConfig
	conn driver.Conn
	emit func(*DailyStats)
	log  *slog.Logger
	meta struct{ tenantID, probeID string }
}

func NewDailyReportGenerator(cfg DailyReportConfig, conn driver.Conn, tenantID, probeID string, emit func(*DailyStats), log *slog.Logger) *DailyReportGenerator {
	return &DailyReportGenerator{
		cfg:  cfg,
		conn: conn,
		emit: emit,
		log:  log,
		meta: struct{ tenantID, probeID string }{tenantID, probeID},
	}
}

// Run generates the daily stats for the given date (YYYY-MM-DD).
// If date is empty, generates for yesterday.
func (g *DailyReportGenerator) Run(ctx context.Context, date string) (*DailyStats, error) {
	if date == "" {
		date = time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	}

	stats := &DailyStats{
		TenantID: g.meta.tenantID,
		ProbeID:  g.meta.probeID,
		Date:     date,
	}

	// Flow statistics
	if err := g.queryFlowStats(ctx, date, stats); err != nil {
		g.log.Warn("daily_report: flow stats failed", "err", err)
	}

	// Alert statistics
	if err := g.queryAlertStats(ctx, date, stats); err != nil {
		g.log.Warn("daily_report: alert stats failed", "err", err)
	}

	// IOC + Suricata counts
	if err := g.queryIOCStats(ctx, date, stats); err != nil {
		g.log.Warn("daily_report: ioc stats failed", "err", err)
	}

	// Top IPs and domains
	if err := g.queryTopEntities(ctx, date, stats); err != nil {
		g.log.Warn("daily_report: top entities failed", "err", err)
	}

	// Compute overall risk score
	stats.RiskScore = g.computeRiskScore(stats)

	g.emit(stats)
	g.log.Info("daily_report: generated",
		"date", date,
		"flows", stats.TotalFlows,
		"alerts", stats.AlertInfo+stats.AlertWarning+stats.AlertCrit,
		"risk_score", stats.RiskScore)

	return stats, nil
}

func (g *DailyReportGenerator) queryFlowStats(ctx context.Context, date string, stats *DailyStats) error {
	query := fmt.Sprintf(`
		SELECT count() AS total_flows,
		       sum(bytes_up + bytes_down) AS total_bytes,
		       uniq(src_ip) AS unique_src,
		       uniq(dst_ip) AS unique_dst
		FROM netsentry.session_flows
		WHERE tenant_id = '%s' AND probe_id = '%s'
		  AND toDate(timestamp) = '%s'`,
		g.meta.tenantID, g.meta.probeID, date)

	row := g.conn.QueryRow(ctx, query)
	return row.Scan(&stats.TotalFlows, &stats.TotalBytes, &stats.UniqueSrcIPs, &stats.UniqueDstIPs)
}

func (g *DailyReportGenerator) queryAlertStats(ctx context.Context, date string, stats *DailyStats) error {
	query := fmt.Sprintf(`
		SELECT countIf(alert_level = 'info') AS info_count,
		       countIf(alert_level = 'warning') AS warn_count,
		       countIf(alert_level = 'critical') AS crit_count
		FROM netsentry.alert_logs
		WHERE tenant_id = '%s' AND probe_id = '%s'
		  AND toDate(timestamp) = '%s'`,
		g.meta.tenantID, g.meta.probeID, date)

	row := g.conn.QueryRow(ctx, query)
	return row.Scan(&stats.AlertInfo, &stats.AlertWarning, &stats.AlertCrit)
}

func (g *DailyReportGenerator) queryIOCStats(ctx context.Context, date string, stats *DailyStats) error {
	// IOC hits
	query := fmt.Sprintf(`
		SELECT count() FROM netsentry.ioc_hits
		WHERE tenant_id = '%s' AND probe_id = '%s'
		  AND toDate(timestamp) = '%s'`,
		g.meta.tenantID, g.meta.probeID, date)
	row := g.conn.QueryRow(ctx, query)
	if err := row.Scan(&stats.IOCHitCount); err != nil {
		return err
	}

	// Suricata events
	query = fmt.Sprintf(`
		SELECT count() FROM netsentry.suricata_events
		WHERE tenant_id = '%s' AND probe_id = '%s'
		  AND toDate(timestamp) = '%s'`,
		g.meta.tenantID, g.meta.probeID, date)
	row = g.conn.QueryRow(ctx, query)
	return row.Scan(&stats.SuricataCount)
}

func (g *DailyReportGenerator) queryTopEntities(ctx context.Context, date string, stats *DailyStats) error {
	// Top source IPs (by alert count)
	query := fmt.Sprintf(`
		SELECT src_ip FROM netsentry.alert_logs
		WHERE tenant_id = '%s' AND probe_id = '%s'
		  AND toDate(timestamp) = '%s' AND src_ip != ''
		GROUP BY src_ip ORDER BY count() DESC LIMIT %d`,
		g.meta.tenantID, g.meta.probeID, date, g.cfg.TopN)
	if ips, err := g.queryStringColumn(ctx, query); err == nil {
		stats.TopSrcIPs = ips
	}

	// Top destination IPs
	query = fmt.Sprintf(`
		SELECT dst_ip FROM netsentry.alert_logs
		WHERE tenant_id = '%s' AND probe_id = '%s'
		  AND toDate(timestamp) = '%s' AND dst_ip != ''
		GROUP BY dst_ip ORDER BY count() DESC LIMIT %d`,
		g.meta.tenantID, g.meta.probeID, date, g.cfg.TopN)
	if ips, err := g.queryStringColumn(ctx, query); err == nil {
		stats.TopDstIPs = ips
	}

	// Top domains (by query count in DNS)
	query = fmt.Sprintf(`
		SELECT domain FROM netsentry.dns_transactions
		WHERE tenant_id = '%s' AND probe_id = '%s'
		  AND toDate(query_ts) = '%s' AND domain != ''
		GROUP BY domain ORDER BY count() DESC LIMIT %d`,
		g.meta.tenantID, g.meta.probeID, date, g.cfg.TopN)
	if doms, err := g.queryStringColumn(ctx, query); err == nil {
		stats.TopDomains = doms
	}

	return nil
}

func (g *DailyReportGenerator) queryStringColumn(ctx context.Context, query string) ([]string, error) {
	rows, err := g.conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err == nil {
			result = append(result, s)
		}
	}
	return result, nil
}

// computeRiskScore produces a 0-N daily risk assessment.
func (g *DailyReportGenerator) computeRiskScore(stats *DailyStats) float32 {
	var score float32

	score += float32(stats.AlertCrit) * g.cfg.WeightCritical
	score += float32(stats.AlertWarning) * g.cfg.WeightWarning
	score += float32(stats.IOCHitCount) * g.cfg.WeightIOC
	score += float32(stats.SuricataCount) * g.cfg.WeightSuricata

	if score > g.cfg.MaxRiskScore {
		score = g.cfg.MaxRiskScore
	}
	return score
}
