package store

import (
	"context"
	"fmt"
	"time"
)

// HealthRow mirrors the probe_health ClickHouse table row.
type HealthRow struct {
	Timestamp        time.Time `json:"timestamp"`
	Status           string    `json:"status"`
	CaptureAlive     uint8     `json:"capture_alive"`
	RxPackets        uint64    `json:"rx_packets"`
	RxBytes          uint64    `json:"rx_bytes"`
	ParseErrors      uint64    `json:"parse_errors"`
	IpcPushed        uint64    `json:"ipc_pushed"`
	IpcDrops         uint64    `json:"ipc_drops"`
	FlowCount        uint64    `json:"flow_count"`
	WorkerRestarts   uint64    `json:"worker_restarts"`
	WorkerStalls     uint64    `json:"worker_stalls"`
	IfaceDownSeconds uint64    `json:"iface_down_seconds"`
	PcapSkipped      uint64    `json:"pcap_skipped"`
	IpcBackpressure  uint64    `json:"ipc_backpressure"`
	FlowEvictions    uint64    `json:"flow_evictions"`
	AgentAlive       uint8     `json:"agent_alive"`
	StorePushed      uint64    `json:"store_pushed"`
	StoreDropped     uint64    `json:"store_dropped"`
	StoreInserted    uint64    `json:"store_inserted"`
	StoreBatchFail   uint64    `json:"store_batch_fail"`
	AlertsEmitted    uint64    `json:"alerts_emitted"`
	CPUPercent       float32   `json:"cpu_percent"`
	MemUsedBytes     uint64    `json:"mem_used_bytes"`
	MemTotalBytes    uint64    `json:"mem_total_bytes"`
	DiskFreeBytes    uint64    `json:"disk_free_bytes"`
	DiskTotalBytes   uint64    `json:"disk_total_bytes"`
	IfaceLinkUp      uint8     `json:"iface_link_up"`
	IfaceRxErrors    uint64    `json:"iface_rx_errors"`
	IfaceTxErrors    uint64    `json:"iface_tx_errors"`
}

// HealthSnapshot is the interface type from the agent main package. We accept
// a generic struct with the same field layout via interface conversion.
// To avoid circular imports, InsertProbeHealth accepts individual fields packed
// in the HealthRow struct.

// InsertProbeHealth inserts one health snapshot row.
func (ch *ClickHouse) InsertProbeHealth(ctx context.Context, tenantID, probeID string, snap interface {
	GetHealthRow() HealthRow
}) error {
	row := snap.GetHealthRow()
	return ch.insertHealthRow(ctx, tenantID, probeID, row)
}

// InsertProbeHealthRaw inserts using a pre-built HealthRow (avoids interface).
func (ch *ClickHouse) InsertProbeHealthRaw(ctx context.Context, tenantID, probeID string, row HealthRow) error {
	return ch.insertHealthRow(ctx, tenantID, probeID, row)
}

func (ch *ClickHouse) insertHealthRow(ctx context.Context, tenantID, probeID string, row HealthRow) error {
	batch, err := ch.conn.PrepareBatch(ctx, `INSERT INTO siteguard.probe_health (
		tenant_id, probe_id, timestamp, status,
		capture_alive, rx_packets, rx_bytes, parse_errors,
		ipc_pushed, ipc_drops, flow_count,
		worker_restarts, worker_stalls, iface_down_seconds,
		pcap_skipped, ipc_backpressure, flow_evictions,
		agent_alive, store_pushed, store_dropped, store_inserted, store_batch_fail, alerts_emitted,
		cpu_percent, mem_used_bytes, mem_total_bytes, disk_free_bytes, disk_total_bytes,
		iface_link_up, iface_rx_errors, iface_tx_errors
	)`)
	if err != nil {
		return fmt.Errorf("probe_health prepare: %w", err)
	}
	err = batch.Append(
		tenantID, probeID, row.Timestamp, row.Status,
		row.CaptureAlive, row.RxPackets, row.RxBytes, row.ParseErrors,
		row.IpcPushed, row.IpcDrops, row.FlowCount,
		row.WorkerRestarts, row.WorkerStalls, row.IfaceDownSeconds,
		row.PcapSkipped, row.IpcBackpressure, row.FlowEvictions,
		row.AgentAlive, row.StorePushed, row.StoreDropped, row.StoreInserted, row.StoreBatchFail, row.AlertsEmitted,
		row.CPUPercent, row.MemUsedBytes, row.MemTotalBytes, row.DiskFreeBytes, row.DiskTotalBytes,
		row.IfaceLinkUp, row.IfaceRxErrors, row.IfaceTxErrors,
	)
	if err != nil {
		return fmt.Errorf("probe_health append: %w", err)
	}
	return batch.Send()
}

// QueryProbeHealth returns health rows within a time range.
// since/until are RFC3339 strings. If until is empty, defaults to now.
func (ch *ClickHouse) QueryProbeHealth(ctx context.Context, since, until string) ([]HealthRow, error) {
	sinceT, err := time.Parse(time.RFC3339, since)
	if err != nil {
		// Try simpler format
		sinceT, err = time.Parse("2006-01-02T15:04:05", since)
		if err != nil {
			return nil, fmt.Errorf("parse since: %w", err)
		}
	}
	untilT := time.Now()
	if until != "" {
		untilT, err = time.Parse(time.RFC3339, until)
		if err != nil {
			untilT, err = time.Parse("2006-01-02T15:04:05", until)
			if err != nil {
				return nil, fmt.Errorf("parse until: %w", err)
			}
		}
	}

	rows, err := ch.conn.Query(ctx, `
		SELECT timestamp, status,
			capture_alive, rx_packets, rx_bytes, parse_errors,
			ipc_pushed, ipc_drops, flow_count,
			worker_restarts, worker_stalls, iface_down_seconds,
			pcap_skipped, ipc_backpressure, flow_evictions,
			agent_alive, store_pushed, store_dropped, store_inserted, store_batch_fail, alerts_emitted,
			cpu_percent, mem_used_bytes, mem_total_bytes, disk_free_bytes, disk_total_bytes,
			iface_link_up, iface_rx_errors, iface_tx_errors
		FROM siteguard.probe_health
		WHERE tenant_id = $1 AND probe_id = $2
		  AND timestamp >= $3 AND timestamp <= $4
		ORDER BY timestamp
		LIMIT 2000`,
		ch.cfg.TenantID, ch.cfg.ProbeID, sinceT, untilT,
	)
	if err != nil {
		return nil, fmt.Errorf("probe_health query: %w", err)
	}
	defer rows.Close()

	var result []HealthRow
	for rows.Next() {
		var r HealthRow
		if err := rows.Scan(
			&r.Timestamp, &r.Status,
			&r.CaptureAlive, &r.RxPackets, &r.RxBytes, &r.ParseErrors,
			&r.IpcPushed, &r.IpcDrops, &r.FlowCount,
			&r.WorkerRestarts, &r.WorkerStalls, &r.IfaceDownSeconds,
			&r.PcapSkipped, &r.IpcBackpressure, &r.FlowEvictions,
			&r.AgentAlive, &r.StorePushed, &r.StoreDropped, &r.StoreInserted, &r.StoreBatchFail, &r.AlertsEmitted,
			&r.CPUPercent, &r.MemUsedBytes, &r.MemTotalBytes, &r.DiskFreeBytes, &r.DiskTotalBytes,
			&r.IfaceLinkUp, &r.IfaceRxErrors, &r.IfaceTxErrors,
		); err != nil {
			return nil, fmt.Errorf("probe_health scan: %w", err)
		}
		result = append(result, r)
	}
	return result, nil
}

// ─── Database diagnostics (for ops/database endpoint) ───────────────────────

// Ping verifies ClickHouse connectivity.
func (ch *ClickHouse) Ping(ctx context.Context) error {
	return ch.conn.Ping(ctx)
}

// ServerVersion returns the ClickHouse server version string.
func (ch *ClickHouse) ServerVersion(ctx context.Context) (string, error) {
	var ver string
	row := ch.conn.QueryRow(ctx, "SELECT version()")
	err := row.Scan(&ver)
	return ver, err
}

// ServerUptime returns how long ClickHouse has been running (seconds).
func (ch *ClickHouse) ServerUptime(ctx context.Context) (uint64, error) {
	var up uint64
	row := ch.conn.QueryRow(ctx, "SELECT uptime()")
	err := row.Scan(&up)
	return up, err
}

// TableSizeInfo holds per-table storage statistics.
type TableSizeInfo struct {
	Table string
	Rows  uint64
	Bytes uint64
	Parts uint64
}

// TableSizes returns row counts and byte sizes for all siteguard.* tables.
func (ch *ClickHouse) TableSizes(ctx context.Context) ([]TableSizeInfo, error) {
	rows, err := ch.conn.Query(ctx, `
		SELECT table, sum(rows), sum(bytes), count()
		FROM system.parts
		WHERE database = 'siteguard' AND active = 1
		GROUP BY table
		ORDER BY table`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []TableSizeInfo
	for rows.Next() {
		var t TableSizeInfo
		if err := rows.Scan(&t.Table, &t.Rows, &t.Bytes, &t.Parts); err != nil {
			return nil, err
		}
		result = append(result, t)
	}
	return result, nil
}
