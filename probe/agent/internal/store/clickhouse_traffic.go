package store

import (
	"context"
	"fmt"
	"time"
)

// TrafficMetric1mRow mirrors netsentry.traffic_metrics_1m.
type TrafficMetric1mRow struct {
	Timestamp   time.Time `json:"timestamp"`
	AvgBps      uint64    `json:"avg_bps"`
	MaxBps      uint64    `json:"max_bps"`
	AvgPps      uint64    `json:"avg_pps"`
	MaxPps      uint64    `json:"max_pps"`
	NewConns    uint64    `json:"new_conns"`
	OnlineUsers uint32    `json:"online_users"`
}

// InsertTrafficMetric1m persists one minute-rollup row.
func (ch *ClickHouse) InsertTrafficMetric1m(ctx context.Context, tenantID, probeID string, row TrafficMetric1mRow) error {
	batch, err := ch.conn.PrepareBatch(ctx, `INSERT INTO netsentry.traffic_metrics_1m (
		tenant_id, probe_id, timestamp,
		avg_bps, max_bps, avg_pps, max_pps,
		new_conns, online_users
	)`)
	if err != nil {
		return fmt.Errorf("traffic_metrics_1m prepare: %w", err)
	}
	if err := batch.Append(
		tenantID, probeID, row.Timestamp,
		row.AvgBps, row.MaxBps, row.AvgPps, row.MaxPps,
		row.NewConns, row.OnlineUsers,
	); err != nil {
		return fmt.Errorf("traffic_metrics_1m append: %w", err)
	}
	return batch.Send()
}

// TrafficHistoryBucket is a single bucket in the /history/traffic response.
// For range=day the bucket size is 1 minute (raw rows). For range=week it's
// 15 minutes; for range=month it's 1 hour. Averages are re-averaged across
// the underlying 1-minute rows in the bucket; peaks take max.
type TrafficHistoryBucket struct {
	Timestamp   time.Time `json:"timestamp"`
	AvgBps      uint64    `json:"avg_bps"`
	MaxBps      uint64    `json:"max_bps"`
	AvgPps      uint64    `json:"avg_pps"`
	MaxPps      uint64    `json:"max_pps"`
	NewConns    uint64    `json:"new_conns"`
	OnlineUsers uint32    `json:"online_users"`
}

// QueryTrafficHistory returns time-bucketed rows over a range preset.
// rng ∈ {"day", "week", "month"}. Bucket sizes / windows are chosen for
// reasonable chart density: day=1min×1440, week=15min×672, month=1h×720.
func (ch *ClickHouse) QueryTrafficHistory(ctx context.Context, tenantID, probeID, rng string) ([]TrafficHistoryBucket, error) {
	var (
		window     string
		bucketExpr string
	)
	switch rng {
	case "week":
		window = "INTERVAL 7 DAY"
		bucketExpr = "toStartOfInterval(timestamp, INTERVAL 15 MINUTE)"
	case "month":
		window = "INTERVAL 30 DAY"
		bucketExpr = "toStartOfHour(timestamp)"
	default: // "day"
		window = "INTERVAL 24 HOUR"
		bucketExpr = "toStartOfMinute(timestamp)"
	}
	query := fmt.Sprintf(`
		SELECT
			%s AS bucket,
			toUInt64(round(avg(avg_bps)))  AS avg_bps,
			max(max_bps)                    AS max_bps,
			toUInt64(round(avg(avg_pps)))  AS avg_pps,
			max(max_pps)                    AS max_pps,
			sum(new_conns)                  AS new_conns,
			toUInt32(round(avg(online_users))) AS online_users
		FROM netsentry.traffic_metrics_1m
		WHERE tenant_id = ? AND probe_id = ?
		  AND timestamp >= now() - %s
		GROUP BY bucket
		ORDER BY bucket ASC
	`, bucketExpr, window)

	rows, err := ch.conn.Query(ctx, query, tenantID, probeID)
	if err != nil {
		return nil, fmt.Errorf("traffic_metrics_1m query: %w", err)
	}
	defer rows.Close()
	out := make([]TrafficHistoryBucket, 0, 1024)
	for rows.Next() {
		var b TrafficHistoryBucket
		if err := rows.Scan(&b.Timestamp, &b.AvgBps, &b.MaxBps, &b.AvgPps, &b.MaxPps, &b.NewConns, &b.OnlineUsers); err != nil {
			return nil, fmt.Errorf("traffic_metrics_1m scan: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
