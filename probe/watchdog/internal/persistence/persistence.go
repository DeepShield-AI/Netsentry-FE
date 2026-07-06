package persistence

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"netsentry/probe/watchdog/internal/scrape"
	"netsentry/probe/watchdog/internal/supervisor"
	"netsentry/probe/watchdog/internal/sysmon"
)

// Writer persists health snapshots to ClickHouse.
type Writer struct {
	conn     driver.Conn
	tenantID string
	probeID  string
}

// New opens a ClickHouse connection for health writes.
func New(dsn, tenantID, probeID string) (*Writer, error) {
	if dsn == "" {
		return nil, nil // disabled
	}
	opts, err := clickhouse.ParseDSN(dsn)
	if err != nil {
		return nil, fmt.Errorf("persistence: parse DSN: %w", err)
	}
	conn, err := clickhouse.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("persistence: open: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := conn.Ping(ctx); err != nil {
		return nil, fmt.Errorf("persistence: ping: %w", err)
	}
	return &Writer{conn: conn, tenantID: tenantID, probeID: probeID}, nil
}

// WriteHealth inserts one health snapshot row with full pipeline + system data.
func (w *Writer) WriteHealth(ctx context.Context, status string, sys sysmon.Snapshot, procs map[string]supervisor.ProcessState, agent scrape.AgentStats) {
	if w == nil {
		return
	}

	captureAlive := uint8(0)
	agentAlive := uint8(0)

	if ps, ok := procs["capture"]; ok && ps.Alive {
		captureAlive = 1
	}
	if ps, ok := procs["agent"]; ok && ps.Alive {
		agentAlive = 1
	}

	ifaceLinkUp := uint8(0)
	if sys.IfaceLinkUp {
		ifaceLinkUp = 1
	}

	batch, err := w.conn.PrepareBatch(ctx, `INSERT INTO netsentry.probe_health (
		tenant_id, probe_id, timestamp, status,
		capture_alive, rx_packets, rx_bytes, parse_errors,
		ipc_pushed, ipc_drops, flow_count,
		worker_restarts, worker_stalls, iface_down_seconds,
		pcap_skipped, ipc_backpressure, flow_evictions,
		clickhouse_alive,
		agent_alive, store_pushed, store_dropped, store_inserted, store_batch_fail, alerts_emitted,
		cpu_percent, mem_used_bytes, mem_total_bytes, disk_free_bytes, disk_total_bytes,
		iface_link_up, iface_rx_errors, iface_tx_errors
	)`)
	if err != nil {
		slog.Warn("persistence: prepare failed", "err", err)
		return
	}

	err = batch.Append(
		w.tenantID, w.probeID, time.Now(), status,
		captureAlive, agent.CaptureRxPackets, agent.CaptureRxBytes, agent.ParseErrors,
		agent.CaptureIpcPushed, agent.CaptureIpcDrops, agent.CaptureFlowCount,
		agent.WorkerRestarts, agent.WorkerStalls, agent.IfaceDownSeconds,
		agent.PcapSkipped, agent.IpcBackpressure, agent.FlowEvictions,
		uint8(1), // clickhouse_alive: if we're inserting, it's alive
		agentAlive, agent.StorePushed, agent.StoreDropped, agent.StoreInserted, agent.StoreBatchFail, agent.AlertsEmitted,
		sys.CPUPercent, sys.MemUsedBytes, sys.MemTotalBytes, sys.DiskFreeBytes, sys.DiskTotalBytes,
		ifaceLinkUp, sys.IfaceRxErrors, sys.IfaceTxErrors,
	)
	if err != nil {
		slog.Warn("persistence: append failed", "err", err)
		return
	}
	if err := batch.Send(); err != nil {
		slog.Warn("persistence: send failed", "err", err)
	}
}

func (w *Writer) Close() {
	if w != nil && w.conn != nil {
		w.conn.Close()
	}
}
