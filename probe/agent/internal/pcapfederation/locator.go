package pcapfederation

// locator.go — Segment Locator: queries ClickHouse pcap_segments to discover
// which probes hold segments for a given time range. This is the Level 2
// index lookup in the multi-level indexing system.

import (
	"context"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// Locator queries the global segment registry (pcap_segments) to find which
// probes hold segments covering a given time range.
type Locator struct {
	conn     driver.Conn
	tenantID string
}

// NewLocator creates a segment locator using the given ClickHouse connection.
func NewLocator(conn driver.Conn, tenantID string) *Locator {
	return &Locator{conn: conn, tenantID: tenantID}
}

// LocateSegments finds all segments across all probes that overlap the given
// time range [sinceNs, untilNs]. Returns segments grouped implicitly by the
// probe_id field. Zero since/until means unbounded on that side.
func (l *Locator) LocateSegments(ctx context.Context, sinceNs, untilNs int64) ([]SegmentLocation, error) {
	var clauses []string
	var args []any

	clauses = append(clauses, "tenant_id = ?")
	args = append(args, l.tenantID)

	if sinceNs > 0 {
		// Segment must end AFTER our since bound.
		t := time.Unix(0, sinceNs)
		clauses = append(clauses, "ts_end >= ?")
		args = append(args, t)
	}
	if untilNs > 0 {
		// Segment must start BEFORE our until bound.
		t := time.Unix(0, untilNs)
		clauses = append(clauses, "ts_start <= ?")
		args = append(args, t)
	}

	query := `
		SELECT segment_id, probe_id, name, path, store_node, ts_start, ts_end
		FROM netsentry.pcap_segments
		WHERE ` + joinClauses(clauses) + `
		ORDER BY ts_start ASC
		LIMIT 10000
	`

	rows, err := l.conn.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("locate segments: %w", err)
	}
	defer rows.Close()

	var results []SegmentLocation
	for rows.Next() {
		var s SegmentLocation
		if err := rows.Scan(
			&s.SegmentID, &s.ProbeID, &s.Name, &s.Path, &s.StoreNode,
			&s.TsStart, &s.TsEnd,
		); err != nil {
			return results, fmt.Errorf("locate segments scan: %w", err)
		}
		results = append(results, s)
	}
	return results, rows.Err()
}

// LocateSegmentsForProbe is like LocateSegments but filtered to a specific probe.
func (l *Locator) LocateSegmentsForProbe(ctx context.Context, probeID string, sinceNs, untilNs int64) ([]SegmentLocation, error) {
	var clauses []string
	var args []any

	clauses = append(clauses, "tenant_id = ?")
	args = append(args, l.tenantID)
	clauses = append(clauses, "probe_id = ?")
	args = append(args, probeID)

	if sinceNs > 0 {
		t := time.Unix(0, sinceNs)
		clauses = append(clauses, "ts_end >= ?")
		args = append(args, t)
	}
	if untilNs > 0 {
		t := time.Unix(0, untilNs)
		clauses = append(clauses, "ts_start <= ?")
		args = append(args, t)
	}

	query := `
		SELECT segment_id, probe_id, name, path, store_node, ts_start, ts_end
		FROM netsentry.pcap_segments FINAL
		WHERE ` + joinClauses(clauses) + `
		ORDER BY ts_start ASC
		LIMIT 10000
	`

	rows, err := l.conn.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("locate segments for probe: %w", err)
	}
	defer rows.Close()

	var results []SegmentLocation
	for rows.Next() {
		var s SegmentLocation
		if err := rows.Scan(
			&s.SegmentID, &s.ProbeID, &s.Name, &s.Path, &s.StoreNode,
			&s.TsStart, &s.TsEnd,
		); err != nil {
			return results, fmt.Errorf("locate scan: %w", err)
		}
		results = append(results, s)
	}
	return results, rows.Err()
}

// joinClauses joins WHERE conditions with AND.
func joinClauses(clauses []string) string {
	if len(clauses) == 0 {
		return "1"
	}
	result := clauses[0]
	for _, c := range clauses[1:] {
		result += " AND " + c
	}
	return result
}
