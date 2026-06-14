// janitor.go — row-count retention. ClickHouse TTL caps data by *age*; this
// caps it by *row count* per table (configurable via agent.yaml
// store.retention.max_rows). The janitor keeps the newest N rows for this
// (tenant_id, probe_id) and prunes the rest with a single ALTER … DELETE.
//
// Mutations are cheap at the cadence we run them (default every 5 min) and
// are scoped to the probe's own partition keys.

package store

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// RetentionTSCol maps each retention-managed table to its time column.
var RetentionTSCol = map[string]string{
	"session_flows":     "timestamp",
	"flow_features":     "timestamp",
	"l2_frames":         "timestamp",
	"dns_sessions":      "timestamp",
	"http_sessions":     "timestamp",
	"tls_sessions":      "timestamp",
	"icmp_sessions":     "timestamp",
	"dns_transactions":  "query_ts",
	"http_transactions": "request_ts",
	"alert_logs":        "timestamp",
}

// PruneToMaxRows keeps at most maxRows newest rows (by tsCol) for this
// agent's (tenant_id, probe_id) in `table`, deleting the rest. A maxRows of
// <= 0 is a no-op (unlimited). Returns true if a delete was issued.
func (c *ClickHouse) PruneToMaxRows(ctx context.Context, table, tsCol string, maxRows int) (bool, error) {
	if maxRows <= 0 {
		return false, nil
	}
	// Find the timestamp of the row at position `maxRows` (0-indexed offset)
	// when ordered newest-first. Everything strictly older than this cutoff
	// is surplus. If the OFFSET lands past the end, there's nothing to do.
	var cutoff time.Time
	q := fmt.Sprintf(
		"SELECT %s FROM siteguard.%s WHERE tenant_id = ? AND probe_id = ? "+
			"ORDER BY %s DESC LIMIT 1 OFFSET ?",
		tsCol, table, tsCol,
	)
	if err := c.conn.QueryRow(ctx, q, c.cfg.TenantID, c.cfg.ProbeID, uint64(maxRows)).Scan(&cutoff); err != nil {
		// No row at that offset → under the cap (or empty table). Treat any
		// scan failure here as "nothing to prune" to avoid accidental deletes.
		return false, nil
	}
	del := fmt.Sprintf(
		"ALTER TABLE siteguard.%s DELETE WHERE tenant_id = ? AND probe_id = ? AND %s < ?",
		table, tsCol,
	)
	if err := c.conn.Exec(ctx, del, c.cfg.TenantID, c.cfg.ProbeID, cutoff); err != nil {
		return false, fmt.Errorf("prune %s: %w", table, err)
	}
	return true, nil
}

// RunRetention runs PruneToMaxRows for every configured table on a ticker
// until ctx is cancelled. It runs one immediate pass on start. `maxRows`
// keys are table names; unknown tables are skipped.
func (c *ClickHouse) RunRetention(ctx context.Context, interval time.Duration, maxRows map[string]int) {
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	sweep := func() {
		for table, limit := range maxRows {
			tsCol, ok := RetentionTSCol[table]
			if !ok || limit <= 0 {
				continue
			}
			sweepCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			pruned, err := c.PruneToMaxRows(sweepCtx, table, tsCol, limit)
			cancel()
			if err != nil {
				slog.Error("retention prune failed", "table", table, "err", err)
			} else if pruned {
				slog.Info("retention pruned table", "table", table, "max_rows", limit)
			}
		}
	}

	sweep()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			sweep()
		}
	}
}
