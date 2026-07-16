package main

import (
	"bufio"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"netsentry/probe/agent/internal/pipeline"
	"netsentry/probe/agent/internal/store"
)

// dropRateWindow tracks the previous cumulative counters so the handler can
// report a WINDOWED (recent) drop rate instead of the misleading lifetime
// average. The rate is computed as Δdrops / (Δdrops + Δpushed) over the
// elapsed interval since the last sample.
type dropRateWindow struct {
	mu         sync.Mutex
	prevPushed uint64
	prevDrops  uint64
	prevStoreP uint64
	prevStoreD uint64
	prevTime   time.Time
	// Cached last-computed windowed values (so multiple/rapid refreshes or
	// concurrent clients see a stable value between real samples).
	ipcPct      float64
	storePct    float64
	pushedPerS  float64
	droppedPerS float64
}

// packetDropDebugHandler serves GET /debug/packet-drops — a comprehensive
// view of every drop/loss point in the capture→agent→store pipeline, plus
// kernel NIC statistics and relevant log lines.
func packetDropDebugHandler(stats *pipeline.Stats, st store.Store, logDir string) http.HandlerFunc {
	win := &dropRateWindow{}
	return func(w http.ResponseWriter, r *http.Request) {
		// ── 1. IPC ring (capture → agent) ────────────────────────────
		ipcPushed := stats.CaptureIpcPushed.Load()
		ipcDrops := stats.CaptureIpcDrops.Load()
		// Lifetime (cumulative) rate — kept for reference / totals.
		var ipcDropRateTotal float64
		if total := ipcPushed + ipcDrops; total > 0 {
			ipcDropRateTotal = float64(ipcDrops) / float64(total) * 100
		}

		// ── 2. Store (agent → ClickHouse) ────────────────────────────
		ss := st.Stats()
		storePushed := ss.Pushed.Load()
		storeDropped := ss.Dropped.Load()
		var storeDropRate float64
		if total := storePushed + storeDropped; total > 0 {
			storeDropRate = float64(storeDropped) / float64(total) * 100
		}
		var storeLastErr string
		if p := ss.LastErrMsg.Load(); p != nil {
			storeLastErr = *p
		}

		// ── 3. Pipeline counters ─────────────────────────────────────
		pipelineCounters := map[string]uint64{
			"packets_received":    stats.Packets.Load(),
			"bytes_received":      stats.Bytes.Load(),
			"flows_seen":          stats.Flows.Load(),
			"parse_errors":        stats.ParseErrors.Load(),
			"tcp_retransmits":     stats.TCPRetransmits.Load(),
			"ipc_backpressure":    stats.IpcBackpressure.Load(),
			"flow_evictions":      stats.FlowEvictions.Load(),
			"flow_filtered":       stats.FlowFiltered.Load(),
			"worker_restarts":     stats.WorkerRestarts.Load(),
			"worker_stalls":       stats.WorkerStalls.Load(),
			"iface_down_seconds":  stats.IfaceDownSeconds.Load(),
			"pcap_skipped":        stats.PcapSkipped.Load(),
			"dropped_ipc":         stats.DroppedIPC.Load(),
			"flow_snapshots_shed": stats.FlowSnapshotsShed.Load(),
			"syn_count":           stats.SYNCount.Load(),
			"synack_count":        stats.SYNACKCount.Load(),
		}

		// SYN loss: SYN sent but no SYN-ACK received
		synCount := stats.SYNCount.Load()
		synAckCount := stats.SYNACKCount.Load()
		var synLossRate float64
		if synCount > 0 {
			synLossRate = float64(synCount-synAckCount) / float64(synCount) * 100
			if synLossRate < 0 {
				synLossRate = 0
			}
		}

		// ── 4. Kernel NIC drop stats ─────────────────────────────────
		nicDrops := readNICDropStats()

		// ── 5. Recent log lines about drops/errors ───────────────────
		logLines := readDropRelatedLogs(logDir, 100)

		// ── 6. Capture-side stats ────────────────────────────────────
		captureRxPkts := stats.CaptureRxPackets.Load()
		captureRxBytes := stats.CaptureRxBytes.Load()
		captureFlowCount := stats.CaptureFlowCount.Load()

		// ── Windowed (recent) drop rate ──────────────────────────────
		// Compute Δ over the elapsed interval since the last sample. This
		// reflects the CURRENT drop rate, not the lifetime average which
		// is dominated by historical bursts and never decreases.
		win.mu.Lock()
		now := time.Now()
		if !win.prevTime.IsZero() {
			dt := now.Sub(win.prevTime).Seconds()
			// Only recompute when at least 0.5s elapsed to avoid noise from
			// rapid/concurrent refreshes; otherwise reuse cached values.
			if dt >= 0.5 {
				dP := ipcPushed - win.prevPushed
				dD := ipcDrops - win.prevDrops
				if t := dP + dD; t > 0 {
					win.ipcPct = float64(dD) / float64(t) * 100
				} else {
					win.ipcPct = 0
				}
				win.pushedPerS = float64(dP) / dt
				win.droppedPerS = float64(dD) / dt

				sP := storePushed - win.prevStoreP
				sD := storeDropped - win.prevStoreD
				if t := sP + sD; t > 0 {
					win.storePct = float64(sD) / float64(t) * 100
				} else {
					win.storePct = 0
				}

				win.prevPushed = ipcPushed
				win.prevDrops = ipcDrops
				win.prevStoreP = storePushed
				win.prevStoreD = storeDropped
				win.prevTime = now
			}
		} else {
			// First sample: seed baseline, report lifetime as best estimate.
			win.prevPushed = ipcPushed
			win.prevDrops = ipcDrops
			win.prevStoreP = storePushed
			win.prevStoreD = storeDropped
			win.prevTime = now
			win.ipcPct = ipcDropRateTotal
			win.storePct = storeDropRate
		}
		ipcDropPctWindow := win.ipcPct
		storeDropPctWindow := win.storePct
		pushedPerS := win.pushedPerS
		droppedPerS := win.droppedPerS
		win.mu.Unlock()

		writeJSON(w, http.StatusOK, map[string]any{
			"timestamp": now.Format("2006-01-02 15:04:05"),
			"capture": map[string]any{
				"rx_packets": captureRxPkts,
				"rx_bytes":   captureRxBytes,
				"flow_count": captureFlowCount,
				"ipc_pushed": ipcPushed,
				"ipc_drops":  ipcDrops,
				// Windowed (recent) rate — this is the primary KPI.
				"ipc_drop_pct": ipcDropPctWindow,
				// Lifetime cumulative rate, for reference.
				"ipc_drop_pct_total": ipcDropRateTotal,
				"ipc_pushed_per_s":   pushedPerS,
				"ipc_dropped_per_s":  droppedPerS,
			},
			"store": map[string]any{
				"pushed":            storePushed,
				"dropped":           storeDropped,
				"drop_pct":          storeDropPctWindow,
				"drop_pct_total":    storeDropRate,
				"inserted":          ss.Inserted.Load(),
				"batch_ok":          ss.BatchOK.Load(),
				"batch_fail":        ss.BatchFail.Load(),
				"backpressure_hits": ss.BackpressureHits.Load(),
				"last_error":        storeLastErr,
			},
			"pipeline": pipelineCounters,
			"tcp": map[string]any{
				"syn_count":      synCount,
				"synack_count":   synAckCount,
				"syn_loss_pct":   synLossRate,
				"retransmits":    stats.TCPRetransmits.Load(),
				"avg_latency_ms": stats.AvgLatencyMs(),
			},
			"nic_drops": nicDrops,
			"logs":      logLines,
		})
	}
}

// nicDropInfo holds per-interface kernel drop counters.
type nicDropInfo struct {
	Name       string `json:"name"`
	RxDropped  uint64 `json:"rx_dropped"`
	TxDropped  uint64 `json:"tx_dropped"`
	RxErrors   uint64 `json:"rx_errors"`
	TxErrors   uint64 `json:"tx_errors"`
	RxOver     uint64 `json:"rx_overruns"`
	Collisions uint64 `json:"collisions"`
}

// readNICDropStats reads /proc/net/dev for per-interface drop counters.
func readNICDropStats() []nicDropInfo {
	f, err := os.Open("/proc/net/dev")
	if err != nil {
		return nil
	}
	defer f.Close()

	var result []nicDropInfo
	scanner := bufio.NewScanner(f)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		if lineNo <= 2 { // skip header lines
			continue
		}
		line := scanner.Text()
		colonIdx := strings.Index(line, ":")
		if colonIdx < 0 {
			continue
		}
		name := strings.TrimSpace(line[:colonIdx])
		if name == "lo" {
			continue
		}
		fields := strings.Fields(line[colonIdx+1:])
		// /proc/net/dev columns:
		// RX: bytes packets errs drop fifo frame compressed multicast
		// TX: bytes packets errs drop fifo colls carrier compressed
		if len(fields) < 16 {
			continue
		}
		rxDrop, _ := strconv.ParseUint(fields[3], 10, 64)
		rxErr, _ := strconv.ParseUint(fields[2], 10, 64)
		rxOver, _ := strconv.ParseUint(fields[4], 10, 64) // fifo = overrun
		txDrop, _ := strconv.ParseUint(fields[11], 10, 64)
		txErr, _ := strconv.ParseUint(fields[10], 10, 64)
		colls, _ := strconv.ParseUint(fields[13], 10, 64)

		if rxDrop > 0 || txDrop > 0 || rxErr > 0 || txErr > 0 || rxOver > 0 || colls > 0 {
			result = append(result, nicDropInfo{
				Name:       name,
				RxDropped:  rxDrop,
				TxDropped:  txDrop,
				RxErrors:   rxErr,
				TxErrors:   txErr,
				RxOver:     rxOver,
				Collisions: colls,
			})
		}
	}

	// Also include interfaces with zero drops for context
	if len(result) == 0 {
		// Return at least the main interfaces
		f2, err := os.Open("/proc/net/dev")
		if err != nil {
			return nil
		}
		defer f2.Close()
		scanner2 := bufio.NewScanner(f2)
		ln := 0
		for scanner2.Scan() {
			ln++
			if ln <= 2 {
				continue
			}
			line := scanner2.Text()
			colonIdx := strings.Index(line, ":")
			if colonIdx < 0 {
				continue
			}
			name := strings.TrimSpace(line[:colonIdx])
			if name == "lo" || strings.HasPrefix(name, "veth") {
				continue
			}
			result = append(result, nicDropInfo{Name: name})
		}
	}
	return result
}

// readDropRelatedLogs reads the most recent agent and capture log files,
// extracting lines that mention drops, errors, or loss.
func readDropRelatedLogs(logDir string, maxLines int) []map[string]string {
	today := time.Now().Format("2006-01-02")
	dayDir := filepath.Join(logDir, today)

	var logFiles []string
	entries, err := os.ReadDir(dayDir)
	if err != nil {
		// Try parent dir
		entries, err = os.ReadDir(logDir)
		if err != nil {
			return nil
		}
		dayDir = logDir
	}

	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".log") {
			logFiles = append(logFiles, filepath.Join(dayDir, e.Name()))
		}
	}
	// Sort: newest first
	sort.Slice(logFiles, func(i, j int) bool { return logFiles[i] > logFiles[j] })

	keywords := []string{"drop", "loss", "backpressure", "overflow", "error", "fail", "stall",
		"evict", "timeout", "retransmit", "congestion", "saturated", "ring full"}

	var result []map[string]string
	for _, path := range logFiles {
		lines := tailFileFiltered(path, keywords, maxLines-len(result))
		for _, l := range lines {
			result = append(result, map[string]string{
				"file": filepath.Base(path),
				"line": l,
			})
		}
		if len(result) >= maxLines {
			break
		}
	}
	return result
}

// ansiRe matches ANSI escape sequences (colors, cursor moves, etc.).
var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)

// stripANSI removes all ANSI terminal escape codes from s.
func stripANSI(s string) string { return ansiRe.ReplaceAllString(s, "") }

// tailFileFiltered reads the last N lines of a file that contain any keyword.
func tailFileFiltered(path string, keywords []string, max int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	// Read all lines (log files are typically small per day)
	var allLines []string
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)
	for scanner.Scan() {
		allLines = append(allLines, scanner.Text())
	}

	// Filter from end, newest first
	var result []string
	for i := len(allLines) - 1; i >= 0 && len(result) < max; i-- {
		lower := strings.ToLower(allLines[i])
		for _, kw := range keywords {
			if strings.Contains(lower, kw) {
				result = append(result, stripANSI(allLines[i]))
				break
			}
		}
	}
	return result
}

// debugConfigHandler serves GET /debug/config — capture & agent config
// relevant to packet loss tuning.
func debugConfigHandler(logDir string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Read config.yaml
		cfgPath := filepath.Join(filepath.Dir(logDir), "config", "config.yaml")
		// Try default locations
		for _, p := range []string{
			cfgPath,
			"/root/NetSentry/config/config.yaml",
			"config/config.yaml",
		} {
			data, err := os.ReadFile(p)
			if err == nil {
				writeJSON(w, http.StatusOK, map[string]any{
					"path":    p,
					"content": string(data),
				})
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"path":    "",
			"content": "config not found",
		})
	}
}

// readSoftnetStat reads /proc/net/softnet_stat for per-CPU packet processing stats.
func readSoftnetStat() []map[string]any {
	f, err := os.Open("/proc/net/softnet_stat")
	if err != nil {
		return nil
	}
	defer f.Close()
	var result []map[string]any
	scanner := bufio.NewScanner(f)
	cpu := 0
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 3 {
			continue
		}
		processed, _ := strconv.ParseUint(fields[0], 16, 64)
		dropped, _ := strconv.ParseUint(fields[1], 16, 64)
		timeSqueeze, _ := strconv.ParseUint(fields[2], 16, 64)
		result = append(result, map[string]any{
			"cpu":          cpu,
			"processed":    processed,
			"dropped":      dropped,
			"time_squeeze": timeSqueeze,
		})
		cpu++
	}
	return result
}

// debugSoftnetHandler serves GET /debug/softnet.
func debugSoftnetHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"softnet": readSoftnetStat(),
		})
	}
}
