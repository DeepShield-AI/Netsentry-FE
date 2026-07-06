package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"netsentry/probe/agent/internal/pipeline"
	"netsentry/probe/agent/internal/store"
)

// ─── Health snapshot model ──────────────────────────────────────────────────

// HealthSnapshot is a point-in-time capture of the probe's overall health.
type HealthSnapshot struct {
	Timestamp     time.Time `json:"timestamp"`
	Status        string    `json:"status"`         // ok / degraded / critical
	StatusReasons []string  `json:"status_reasons"` // why degraded/critical (empty when ok)

	// Uptime
	UptimeSeconds      uint64 `json:"uptime_seconds"`       // system uptime (from /proc/uptime)
	AgentUptimeSeconds uint64 `json:"agent_uptime_seconds"` // agent process uptime

	// Capture sidecar
	CaptureAlive     bool   `json:"capture_alive"`
	RxPackets        uint64 `json:"rx_packets"`
	RxBytes          uint64 `json:"rx_bytes"`
	ParseErrors      uint64 `json:"parse_errors"`
	IpcPushed        uint64 `json:"ipc_pushed"`
	IpcDrops         uint64 `json:"ipc_drops"`
	FlowCount        uint64 `json:"flow_count"`
	WorkerRestarts   uint64 `json:"worker_restarts"`
	WorkerStalls     uint64 `json:"worker_stalls"`
	IfaceDownSeconds uint64 `json:"iface_down_seconds"`
	PcapSkipped      uint64 `json:"pcap_skipped"`
	IpcBackpressure  uint64 `json:"ipc_backpressure"`
	FlowEvictions    uint64 `json:"flow_evictions"`

	// Agent
	AgentAlive        bool   `json:"agent_alive"`
	ClickHouseAlive   bool   `json:"clickhouse_alive"`
	StorePushed       uint64 `json:"store_pushed"`
	StoreDropped      uint64 `json:"store_dropped"`
	StoreInserted     uint64 `json:"store_inserted"`
	StoreBatchFail    uint64 `json:"store_batch_fail"`
	StoreBackpressure uint64 `json:"store_backpressure"`
	FlowFiltered      uint64 `json:"flow_filtered"`
	AlertsEmitted     uint64 `json:"alerts_emitted"`

	// System resources
	CPUPercent     float32 `json:"cpu_percent"`
	MemUsedBytes   uint64  `json:"mem_used_bytes"`
	MemTotalBytes  uint64  `json:"mem_total_bytes"`
	DiskFreeBytes  uint64  `json:"disk_free_bytes"`
	DiskTotalBytes uint64  `json:"disk_total_bytes"`

	// Network interface
	IfaceLinkUp   bool   `json:"iface_link_up"`
	IfaceRxErrors uint64 `json:"iface_rx_errors"`
	IfaceTxErrors uint64 `json:"iface_tx_errors"`
}

// ─── Health collector ───────────────────────────────────────────────────────

// HealthCollector periodically collects health snapshots and persists them.
type HealthCollector struct {
	mu        sync.RWMutex
	latest    *HealthSnapshot
	history   []HealthSnapshot // in-memory ring (last N snapshots)
	maxHist   int
	startTime time.Time // agent start time (for uptime calculation)

	// Previous snapshot counters for delta-based degraded detection
	prevWorkerRestarts  uint64
	prevWorkerStalls    uint64
	prevStoreBatchFail  uint64
	prevIpcBackpressure uint64
	prevPcapSkipped     uint64

	stats    *pipeline.Stats
	st       store.Store
	iface    string
	tenantID string
	probeID  string
	chQuery  *store.ClickHouse
}

func NewHealthCollector(
	stats *pipeline.Stats,
	st store.Store,
	chQuery *store.ClickHouse,
	iface, tenantID, probeID string,
) *HealthCollector {
	return &HealthCollector{
		history:   make([]HealthSnapshot, 0, 360),
		maxHist:   360, // ~30 minutes at 5s interval
		startTime: time.Now(),
		stats:     stats,
		st:        st,
		iface:     iface,
		tenantID:  tenantID,
		probeID:   probeID,
		chQuery:   chQuery,
	}
}

// Start begins periodic health collection. Call in a goroutine.
func (hc *HealthCollector) Start(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			snap := hc.collect()
			hc.mu.Lock()
			hc.latest = &snap
			hc.history = append(hc.history, snap)
			if len(hc.history) > hc.maxHist {
				hc.history = hc.history[len(hc.history)-hc.maxHist:]
			}
			hc.mu.Unlock()

			// NOTE: persistence is now handled exclusively by the watchdog process.
			// The watchdog scrapes /stats + /store/stats and writes to probe_health.
			// Agent retains in-memory ring for real-time /ops/health endpoint only.
		}
	}
}

func (hc *HealthCollector) collect() HealthSnapshot {
	now := time.Now()
	snap := HealthSnapshot{
		Timestamp:          now,
		AgentAlive:         true,
		AgentUptimeSeconds: uint64(now.Sub(hc.startTime).Seconds()),
		UptimeSeconds:      systemUptime(),
	}

	// Capture stats from pipeline
	if hc.stats != nil {
		snap.CaptureAlive = hc.stats.Packets.Load() > 0 || hc.stats.Heartbeats.Load() > 0
		snap.RxPackets = hc.stats.Packets.Load()
		snap.RxBytes = hc.stats.Bytes.Load()
		snap.ParseErrors = hc.stats.ParseErrors.Load()
		snap.IpcPushed = hc.stats.Packets.Load()
		snap.IpcDrops = hc.stats.DroppedIPC.Load()
		snap.FlowCount = hc.stats.Flows.Load()
		snap.AlertsEmitted = hc.stats.AlertsEmitted.Load()
		snap.WorkerRestarts = hc.stats.WorkerRestarts.Load()
		snap.WorkerStalls = hc.stats.WorkerStalls.Load()
		snap.IfaceDownSeconds = hc.stats.IfaceDownSeconds.Load()
		snap.PcapSkipped = hc.stats.PcapSkipped.Load()
		snap.IpcBackpressure = hc.stats.IpcBackpressure.Load()
		snap.FlowEvictions = hc.stats.FlowEvictions.Load()
		snap.FlowFiltered = hc.stats.FlowFiltered.Load()
	}

	// Store stats
	if hc.st != nil {
		ss := hc.st.Stats()
		snap.StorePushed = ss.Pushed.Load()
		snap.StoreDropped = ss.Dropped.Load()
		snap.StoreInserted = ss.Inserted.Load()
		snap.StoreBatchFail = ss.BatchFail.Load()
		snap.StoreBackpressure = ss.BackpressureHits.Load()
	}

	// ClickHouse alive check
	if hc.chQuery != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		snap.ClickHouseAlive = hc.chQuery.Ping(ctx) == nil
		cancel()
	}

	// System memory
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	snap.MemUsedBytes = m.Sys
	snap.MemTotalBytes = totalMemoryBytes()

	// Disk
	snap.DiskFreeBytes, snap.DiskTotalBytes = diskStats("/var/lib/netsentry")

	// CPU (simplified: use loadavg / numCPU as approximation)
	snap.CPUPercent = loadAvgPercent()

	// Interface link
	snap.IfaceLinkUp = checkIfaceUp(hc.iface)
	snap.IfaceRxErrors, snap.IfaceTxErrors = ifaceErrors(hc.iface)

	// Determine overall health status
	hc.determineHealthStatus(&snap)
	hc.updatePrevCounters(snap)

	return snap
}

func (hc *HealthCollector) determineHealthStatus(s *HealthSnapshot) {
	var reasons []string

	if !s.CaptureAlive {
		reasons = append(reasons, "Capture 进程未响应")
		s.Status = "critical"
		s.StatusReasons = reasons
		return
	}
	if !s.IfaceLinkUp {
		reasons = append(reasons, "网卡 link down")
	}
	// Delta-based: only degrade if NEW events happened since last check
	if s.WorkerStalls > hc.prevWorkerStalls {
		reasons = append(reasons, fmt.Sprintf("Worker 卡死 (+%d)", s.WorkerStalls-hc.prevWorkerStalls))
	}
	if s.WorkerRestarts > hc.prevWorkerRestarts {
		reasons = append(reasons, fmt.Sprintf("Worker 重启 (+%d)", s.WorkerRestarts-hc.prevWorkerRestarts))
	}
	if s.StoreBatchFail > hc.prevStoreBatchFail {
		reasons = append(reasons, fmt.Sprintf("存储写入失败 (+%d)", s.StoreBatchFail-hc.prevStoreBatchFail))
	}
	if s.IpcBackpressure > hc.prevIpcBackpressure {
		reasons = append(reasons, fmt.Sprintf("IPC 背压 (+%d)", s.IpcBackpressure-hc.prevIpcBackpressure))
	}
	if s.PcapSkipped > hc.prevPcapSkipped {
		reasons = append(reasons, fmt.Sprintf("PCAP 写入跳过 (+%d)", s.PcapSkipped-hc.prevPcapSkipped))
	}

	if len(reasons) > 0 {
		s.Status = "degraded"
		s.StatusReasons = reasons
	} else {
		s.Status = "ok"
		s.StatusReasons = nil
	}
}

func (hc *HealthCollector) updatePrevCounters(s HealthSnapshot) {
	hc.prevWorkerRestarts = s.WorkerRestarts
	hc.prevWorkerStalls = s.WorkerStalls
	hc.prevStoreBatchFail = s.StoreBatchFail
	hc.prevIpcBackpressure = s.IpcBackpressure
	hc.prevPcapSkipped = s.PcapSkipped
}

func (hc *HealthCollector) persist(snap HealthSnapshot) {
	if hc.chQuery == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	row := store.HealthRow{
		Timestamp:        snap.Timestamp,
		Status:           snap.Status,
		CaptureAlive:     boolToU8(snap.CaptureAlive),
		RxPackets:        snap.RxPackets,
		RxBytes:          snap.RxBytes,
		ParseErrors:      snap.ParseErrors,
		IpcPushed:        snap.IpcPushed,
		IpcDrops:         snap.IpcDrops,
		FlowCount:        snap.FlowCount,
		WorkerRestarts:   snap.WorkerRestarts,
		WorkerStalls:     snap.WorkerStalls,
		IfaceDownSeconds: snap.IfaceDownSeconds,
		PcapSkipped:      snap.PcapSkipped,
		IpcBackpressure:  snap.IpcBackpressure,
		FlowEvictions:    snap.FlowEvictions,
		AgentAlive:       boolToU8(snap.AgentAlive),
		StorePushed:      snap.StorePushed,
		StoreDropped:     snap.StoreDropped,
		StoreInserted:    snap.StoreInserted,
		StoreBatchFail:   snap.StoreBatchFail,
		AlertsEmitted:    snap.AlertsEmitted,
		CPUPercent:       snap.CPUPercent,
		MemUsedBytes:     snap.MemUsedBytes,
		MemTotalBytes:    snap.MemTotalBytes,
		DiskFreeBytes:    snap.DiskFreeBytes,
		DiskTotalBytes:   snap.DiskTotalBytes,
		IfaceLinkUp:      boolToU8(snap.IfaceLinkUp),
		IfaceRxErrors:    snap.IfaceRxErrors,
		IfaceTxErrors:    snap.IfaceTxErrors,
	}
	err := hc.chQuery.InsertProbeHealthRaw(ctx, hc.tenantID, hc.probeID, row)
	if err != nil {
		slog.Warn("health: persist failed", "err", err)
	}
}

func boolToU8(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

// Latest returns the most recent snapshot (may be nil on startup).
func (hc *HealthCollector) Latest() *HealthSnapshot {
	hc.mu.RLock()
	defer hc.mu.RUnlock()
	return hc.latest
}

// History returns in-memory snapshots (newest last).
func (hc *HealthCollector) History() []HealthSnapshot {
	hc.mu.RLock()
	defer hc.mu.RUnlock()
	out := make([]HealthSnapshot, len(hc.history))
	copy(out, hc.history)
	return out
}

// ─── HTTP handlers ──────────────────────────────────────────────────────────

func healthSnapshotHandler(hc *HealthCollector) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		snap := hc.Latest()
		if snap == nil {
			writeJSON(w, http.StatusOK, map[string]string{"status": "initializing"})
			return
		}
		writeJSON(w, http.StatusOK, snap)
	}
}

func healthHistoryHandler(hc *HealthCollector, chQuery *store.ClickHouse) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		since := r.URL.Query().Get("since")
		until := r.URL.Query().Get("until")

		// If ClickHouse is available and a time range is specified, query from DB
		if chQuery != nil && since != "" {
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			defer cancel()
			rows, err := chQuery.QueryProbeHealth(ctx, since, until)
			if err != nil {
				slog.Warn("health history query failed", "err", err)
				// Fall through to in-memory
			} else {
				writeJSON(w, http.StatusOK, map[string]any{
					"source": "clickhouse",
					"count":  len(rows),
					"items":  rows,
				})
				return
			}
		}

		// Fallback: in-memory history
		items := hc.History()
		writeJSON(w, http.StatusOK, map[string]any{
			"source": "memory",
			"count":  len(items),
			"items":  items,
		})
	}
}

// ─── System helpers ─────────────────────────────────────────────────────────

func totalMemoryBytes() uint64 {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			var kb uint64
			fmt.Sscanf(line, "MemTotal: %d kB", &kb)
			return kb * 1024
		}
	}
	return 0
}

func diskStats(path string) (free, total uint64) {
	var stat syscallStatfs
	if statfs(path, &stat) == nil {
		free = stat.Bavail * uint64(stat.Bsize)
		total = stat.Blocks * uint64(stat.Bsize)
	}
	return
}

func loadAvgPercent() float32 {
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0
	}
	var load1 float32
	fmt.Sscanf(string(data), "%f", &load1)
	numCPU := float32(runtime.NumCPU())
	if numCPU <= 0 {
		numCPU = 1
	}
	pct := (load1 / numCPU) * 100
	if pct > 100 {
		pct = 100
	}
	return pct
}

func checkIfaceUp(iface string) bool {
	if iface == "" {
		return true
	}
	data, err := os.ReadFile(fmt.Sprintf("/sys/class/net/%s/operstate", iface))
	if err != nil {
		return true // assume up if can't read
	}
	return strings.TrimSpace(string(data)) == "up"
}

func ifaceErrors(iface string) (rx, tx uint64) {
	if iface == "" {
		return 0, 0
	}
	rxData, _ := os.ReadFile(fmt.Sprintf("/sys/class/net/%s/statistics/rx_errors", iface))
	txData, _ := os.ReadFile(fmt.Sprintf("/sys/class/net/%s/statistics/tx_errors", iface))
	fmt.Sscanf(strings.TrimSpace(string(rxData)), "%d", &rx)
	fmt.Sscanf(strings.TrimSpace(string(txData)), "%d", &tx)
	return
}

func systemUptime() uint64 {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	var upSec float64
	fmt.Sscanf(string(data), "%f", &upSec)
	return uint64(upSec)
}
