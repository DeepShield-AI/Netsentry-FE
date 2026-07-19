package analysis

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// BeaconingDetector identifies periodic callback patterns (C2 beaconing).
// Uses session_flows to compute inter-connection interval statistics.
type BeaconingDetector struct {
	cfg  BeaconingConfig
	conn driver.Conn
	emit func(*SecurityEvent)
	log  *slog.Logger
	meta struct{ tenantID, probeID string }
}

func NewBeaconingDetector(cfg BeaconingConfig, conn driver.Conn, tenantID, probeID string, emit func(*SecurityEvent), log *slog.Logger) *BeaconingDetector {
	return &BeaconingDetector{
		cfg:  cfg,
		conn: conn,
		emit: emit,
		log:  log,
		meta: struct{ tenantID, probeID string }{tenantID, probeID},
	}
}

// Run executes beaconing detection over the configured lookback window.
func (b *BeaconingDetector) Run(ctx context.Context) ([]BeaconingResult, error) {
	now := time.Now()
	windowStart := now.Add(-time.Duration(b.cfg.IntervalSeconds) * time.Second)

	// Query: for each (src_ip, dst_ip, dst_port) tuple, compute connection timestamps
	// and check interval regularity.
	query := fmt.Sprintf(`
		WITH conn_times AS (
			SELECT src_ip, dst_ip, dst_port,
			       timestamp,
			       timestamp - lagInFrame(timestamp) OVER (
			           PARTITION BY src_ip, dst_ip, dst_port
			           ORDER BY timestamp
			       ) AS gap_seconds
			FROM netsentry.session_flows
			WHERE tenant_id = '%s'
			  AND probe_id = '%s'
			  AND timestamp >= toDateTime('%s')
			  AND timestamp <= toDateTime('%s')
			  AND protocol = 'TCP'
			  AND bytes_up > 0
		)
		SELECT src_ip, dst_ip, dst_port,
		       count() AS conn_count,
		       avg(gap_seconds) AS avg_gap,
		       stddevPop(gap_seconds) AS gap_stddev
		FROM conn_times
		WHERE gap_seconds > 0 AND gap_seconds < %.0f
		GROUP BY src_ip, dst_ip, dst_port
		HAVING conn_count >= %d AND gap_stddev < %f
		ORDER BY gap_stddev ASC
		LIMIT %d`,
		b.meta.tenantID, b.meta.probeID,
		windowStart.Format("2006-01-02 15:04:05"), now.Format("2006-01-02 15:04:05"),
		b.cfg.MaxGapSeconds, b.cfg.MinConnections, b.cfg.MaxStddevSeconds, b.cfg.MaxResults)

	rows, err := b.conn.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("beaconing query: %w", err)
	}
	defer rows.Close()

	var results []BeaconingResult
	for rows.Next() {
		var srcIP, dstIP string
		var dstPort uint16
		var connCount uint64
		var avgGap, stddev float64
		if err := rows.Scan(&srcIP, &dstIP, &dstPort, &connCount, &avgGap, &stddev); err != nil {
			continue
		}

		// Skip very short intervals (likely normal keep-alive)
		if avgGap < b.cfg.MinGapSeconds {
			continue
		}

		// Compute jitter = stddev/avg (lower = more periodic = more suspicious)
		jitter := stddev / avgGap
		if b.cfg.MaxJitter > 0 && jitter > b.cfg.MaxJitter {
			continue
		}

		// Score: inverse of jitter, capped at 1.0
		score := float32(math.Min(1.0, (1.0-jitter)*0.7+float64(connCount)/200.0*0.3))

		results = append(results, BeaconingResult{
			SrcIP:     srcIP,
			DstIP:     dstIP,
			DstPort:   dstPort,
			ConnCount: int(connCount),
			AvgGapSec: math.Round(avgGap*100) / 100,
			StdDevSec: math.Round(stddev*100) / 100,
			Jitter:    math.Round(jitter*1000) / 1000,
			Score:     score,
		})
	}

	// Emit security events for high-confidence detections
	for i := range results {
		r := &results[i]
		if float64(r.Score) < b.cfg.EmitThreshold {
			continue
		}
		details, _ := json.Marshal(r)
		severity := "warning"
		if float64(r.Score) >= b.cfg.CriticalThreshold {
			severity = "critical"
		}
		b.emit(&SecurityEvent{
			TenantID:  b.meta.tenantID,
			ProbeID:   b.meta.probeID,
			Timestamp: now,
			EventType: "beaconing",
			Severity:  severity,
			SrcIP:     r.SrcIP,
			DstIP:     r.DstIP,
			Port:      r.DstPort,
			Score:     r.Score,
			Details:   string(details),
			KillChain: "c2",
		})
	}

	if len(results) > 0 {
		b.log.Info("beaconing: detections", "count", len(results))
	}
	return results, nil
}
