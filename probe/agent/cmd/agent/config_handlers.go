package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ProbeConfig is the JSON structure persisted to /etc/netsentry/probe.json
// and served via GET/POST /api/config.
type ProbeConfig struct {
	// ── Capture ─────────────────────────────────────────────────────
	Iface    string `json:"iface"`
	Snaplen  int    `json:"snaplen"`
	Workers  string `json:"workers"` // "auto" or JSON array like "[0,1,2,3]"
	BlockSz  int    `json:"block_size"`
	BlockCnt int    `json:"block_count"`
	FrameSz  int    `json:"frame_size"`
	BlockTmo int    `json:"block_timeout_ms"`

	// ── Flow Table ──────────────────────────────────────────────────
	FlowTableSize  int `json:"flow_table_size"`
	FlowExpireSec  int `json:"flow_expire_seconds"`
	SnapshotIvalMs int `json:"snapshot_interval_ms"`

	// ── Agent ───────────────────────────────────────────────────────
	Listen        string `json:"listen"`
	ShmDir        string `json:"shm_dir"`
	ClickHouseDSN string `json:"clickhouse_dsn"`
	TenantID      string `json:"tenant_id"`
	ProbeID       string `json:"probe_id"`
	AlertTTLSec   int    `json:"alert_ttl_seconds"`

	// ── IPC ─────────────────────────────────────────────────────────
	RingCapacity int `json:"ring_capacity"`
	RingSlotSize int `json:"ring_slot_size"`

	// ── 全流量存储 (Full-Traffic PCAP Storage) ──────────────────────
	// Mirrors capture.toml [storage]. Written into the regenerated
	// capture.toml on apply; start.sh reads storage.dir back to wire the
	// agent's --pcap-dir for read/extract.
	StorageEnabled   bool   `json:"storage_enabled"`
	StorageDir       string `json:"storage_dir"`
	StorageMaxDiskMB int    `json:"storage_max_disk_mb"`
	StorageRetentSec int    `json:"storage_retention_seconds"`
	StorageSegmentMB int    `json:"storage_segment_mb"`
	StorageSegmentSc int    `json:"storage_segment_seconds"`
	StorageSnaplen   int    `json:"storage_snaplen"`
}

const configPath = "/etc/netsentry/probe.json"

var configMu sync.Mutex

// DefaultConfig returns a ProbeConfig with sensible defaults.
func DefaultConfig() ProbeConfig {
	hostname, _ := os.Hostname()
	return ProbeConfig{
		Iface:          "eth0",
		Snaplen:        1500,
		Workers:        "auto",
		BlockSz:        1048576,
		BlockCnt:       64,
		FrameSz:        2048,
		BlockTmo:       10,
		FlowTableSize:  65536,
		FlowExpireSec:  60,
		SnapshotIvalMs: 100,
		Listen:         ":7080",
		ShmDir:         "/dev/shm/netsentry",
		ClickHouseDSN:  "clickhouse://default:@127.0.0.1:9000/netsentry",
		TenantID:       "default",
		ProbeID:        "probe-" + hostname,
		AlertTTLSec:    60,
		RingCapacity:   4096,
		RingSlotSize:   2048,
		// Full-traffic storage off by default; sane buffer when enabled.
		StorageEnabled:   false,
		StorageDir:       "/var/lib/netsentry/pcap",
		StorageMaxDiskMB: 4096,
		StorageRetentSec: 0,
		StorageSegmentMB: 256,
		StorageSegmentSc: 300,
		StorageSnaplen:   65535,
	}
}

// normalizeStorage backfills zero-valued storage fields with defaults. Older
// probe.json files (written before full-traffic storage existed) lack these
// keys; without this they'd serialize as 0/"" and produce an invalid
// capture.toml (segment sizes of 0 fail capture-side validation).
func normalizeStorage(cfg *ProbeConfig) {
	if cfg.StorageDir == "" {
		cfg.StorageDir = "/var/lib/netsentry/pcap"
	}
	if cfg.StorageMaxDiskMB <= 0 {
		cfg.StorageMaxDiskMB = 4096
	}
	if cfg.StorageSegmentMB <= 0 {
		cfg.StorageSegmentMB = 256
	}
	if cfg.StorageSegmentSc <= 0 {
		cfg.StorageSegmentSc = 300
	}
	if cfg.StorageSnaplen <= 0 {
		cfg.StorageSnaplen = 65535
	}
	// A single segment must not exceed the whole buffer, else the janitor
	// can never evict below the cap. Clamp defensively.
	if cfg.StorageSegmentMB > cfg.StorageMaxDiskMB {
		cfg.StorageSegmentMB = cfg.StorageMaxDiskMB
	}
}

// loadConfig reads /etc/netsentry/probe.json. If the file doesn't exist,
// returns DefaultConfig and writes it out.
func loadConfig() (ProbeConfig, error) {
	configMu.Lock()
	defer configMu.Unlock()

	data, err := os.ReadFile(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			cfg := DefaultConfig()
			_ = saveConfigLocked(cfg)
			return cfg, nil
		}
		return ProbeConfig{}, err
	}
	var cfg ProbeConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return ProbeConfig{}, err
	}
	normalizeStorage(&cfg)
	return cfg, nil
}

// saveConfigLocked writes the config to disk. Caller must hold configMu.
func saveConfigLocked(cfg ProbeConfig) error {
	dir := filepath.Dir(configPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(configPath, data, 0644)
}

// handleGetConfig serves GET /api/config — returns current config JSON.
func handleGetConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	cfg, err := loadConfig()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// handlePostConfig serves POST /api/config — saves the config and
// triggers a system restart via the launcher script.
func handlePostConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 64*1024))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "read body: " + err.Error()})
		return
	}

	var cfg ProbeConfig
	if err := json.Unmarshal(body, &cfg); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return
	}

	// Validate required fields
	if cfg.Iface == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "iface is required"})
		return
	}
	if cfg.Listen == "" {
		cfg.Listen = ":7080"
	}
	// Backfill/clamp full-traffic storage knobs so a partial payload can't
	// produce a capture.toml that fails capture-side validation.
	normalizeStorage(&cfg)

	configMu.Lock()
	err = saveConfigLocked(cfg)
	configMu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "save: " + err.Error()})
		return
	}

	slog.Info("config updated; scheduling restart in 1s")
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "message": "配置已保存，系统正在重启…"})

	// Give the response time to flush, then restart
	go func() {
		time.Sleep(1 * time.Second)
		restartProbe(cfg)
	}()
}

// restartSentinel is the file the supervisor loop (start.sh) watches.
// Writing this file signals "a config-driven restart is requested" rather
// than "a crash happened". The supervisor picks it up, removes it, and
// re-launches capture+agent in-place without spawning a competing second
// start.sh (which previously caused the "capture 退出" false-crash error).
const restartSentinel = "/tmp/netsentry-restart"

// restartProbe signals the supervising start.sh to restart in-place.
// Steps:
//  1. Write the new capture.toml from the incoming config.
//  2. Create the restart sentinel file (carries restart args).
//  3. Exit the agent. The supervising start.sh sees the agent die, checks
//     the sentinel, and re-launches everything cleanly.
func restartProbe(cfg ProbeConfig) {
	// Write an updated capture.toml from the config
	if err := writeCaptureToml(cfg); err != nil {
		slog.Error("failed to write capture.toml", "err", err)
	}

	// Build restart args for the supervisor to re-exec with.
	args := "--iface " + cfg.Iface + " --listen " + cfg.Listen
	if cfg.ClickHouseDSN == "" {
		args += " --no-clickhouse"
	}

	slog.Warn("requesting restart via sentinel", "sentinel", restartSentinel, "args", args)

	// Write sentinel — the supervisor loop checks this when either process
	// exits. Content is the CLI args to pass on re-exec.
	_ = os.MkdirAll(filepath.Dir(restartSentinel), 0755)
	_ = os.WriteFile(restartSentinel, []byte(args), 0644)

	// Exit cleanly. The supervisor (start.sh) will detect agent death, see
	// the sentinel, kill capture, rebuild, and re-start.
	slog.Info("exiting for restart (sentinel written)")
	os.Exit(0)
}

// writeCaptureToml regenerates the capture.toml from ProbeConfig.
func writeCaptureToml(cfg ProbeConfig) error {
	toml := `# NetSentry capture — auto-generated by config API
# DO NOT EDIT — changes will be overwritten on next config apply

[capture]
iface = "` + cfg.Iface + `"
fanout_id = 0xC0DE
block_size = ` + itoa(cfg.BlockSz) + `
block_count = ` + itoa(cfg.BlockCnt) + `
frame_size = ` + itoa(cfg.FrameSz) + `
block_timeout_ms = ` + itoa(cfg.BlockTmo) + `
snaplen = ` + itoa(cfg.Snaplen) + `
workers = ` + fmtWorkers(cfg.Workers) + `

[flow_table]
size_per_core = ` + itoa(cfg.FlowTableSize) + `
expire_seconds = ` + itoa(cfg.FlowExpireSec) + `
snapshot_interval_ms = ` + itoa(cfg.SnapshotIvalMs) + `

[ipc]
shm_dir = "` + cfg.ShmDir + `"
ring_capacity = ` + itoa(cfg.RingCapacity) + `
ring_slot_size = ` + itoa(cfg.RingSlotSize) + `

[sample]
strategy = "all"
first_n = 10
periodic_every = 100

[control]
listen = "/var/run/netsentry/capture-ctl.sock"
prometheus_port = 9201

[storage]
enabled = ` + btoa(cfg.StorageEnabled) + `
dir = "` + cfg.StorageDir + `"
max_disk_mb = ` + itoa(cfg.StorageMaxDiskMB) + `
retention_seconds = ` + itoa(cfg.StorageRetentSec) + `
segment_mb = ` + itoa(cfg.StorageSegmentMB) + `
segment_seconds = ` + itoa(cfg.StorageSegmentSc) + `
snaplen = ` + itoa(cfg.StorageSnaplen) + `
`
	path := "/tmp/netsentry-capture.toml"
	return os.WriteFile(path, []byte(toml), 0644)
}

func btoa(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func itoa(n int) string {
	return strconv.Itoa(n)
}

// fmtWorkers formats the workers config value for TOML output.
// "auto" → quoted string: "auto"
// "[0, 1, 2]" → bare TOML array: [0, 1, 2]
func fmtWorkers(w string) string {
	s := strings.TrimSpace(w)
	if strings.HasPrefix(s, "[") {
		return s // already a TOML-compatible array literal
	}
	return `"` + s + `"` // string value like "auto"
}

// ── Raw YAML config handlers ────────────────────────────────────────────────

// yamlConfigPath is the path to the unified config.yaml that all NetSentry
// components read. Defaults can be overridden via SetYAMLConfigPath.
var yamlConfigPath = "/root/NetSentry/config/config.yaml"

// SetYAMLConfigPath lets main.go pass the --config flag value.
func SetYAMLConfigPath(p string) { yamlConfigPath = p }

// handleGetYAMLConfig serves GET /api/config/yaml — returns raw YAML text.
func handleGetYAMLConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	data, err := os.ReadFile(yamlConfigPath)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "read: " + err.Error()})
		return
	}
	w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// handlePostYAMLConfig serves POST /api/config/yaml — overwrites config.yaml
// with the request body and restarts. Expects raw YAML text body.
func handlePostYAMLConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 256*1024))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "read body: " + err.Error()})
		return
	}
	if len(body) < 10 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "body too short"})
		return
	}

	// Back up before overwriting
	backupPath := yamlConfigPath + ".bak"
	if orig, err := os.ReadFile(yamlConfigPath); err == nil {
		_ = os.WriteFile(backupPath, orig, 0644)
	}

	if err := os.WriteFile(yamlConfigPath, body, 0644); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "write: " + err.Error()})
		return
	}

	slog.Info("config.yaml updated via API; scheduling restart", "path", yamlConfigPath, "bytes", len(body))
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "message": "配置已保存，系统正在重启…"})

	// Trigger restart via sentinel (same as probe.json flow)
	go func() {
		time.Sleep(1 * time.Second)
		slog.Warn("requesting restart via sentinel (YAML config change)", "sentinel", restartSentinel)
		_ = os.MkdirAll(filepath.Dir(restartSentinel), 0755)
		_ = os.WriteFile(restartSentinel, []byte("yaml-config-change"), 0644)
		slog.Info("exiting for restart (YAML config change)")
		os.Exit(0)
	}()
}
