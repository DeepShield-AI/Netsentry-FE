// Package suricata manages a Suricata IDS subprocess and ingests its
// eve.json alert output into the NetSentry alert pipeline.
//
// Architecture:
//   - Agent generates a minimal suricata.yaml at startup
//   - Suricata runs as a child process with AF_PACKET (independent cluster-id)
//   - A goroutine tails eve.json, parsing alert events into model.Alert
//   - Alerts flow through the existing limiter → cache → ClickHouse pipeline
//   - Suricata lifecycle (start / stop / crash-restart) is fully managed
//   - Rule updates (suricata-update) run on a configurable schedule
package suricata

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"netsentry/probe/agent/pkg/model"
)

// ─── Configuration ──────────────────────────────────────────────────────────

// Config holds Suricata integration settings from agent.yaml / config.yaml.
type Config struct {
	Enabled         bool   `yaml:"enabled"`
	BinPath         string `yaml:"bin_path"`          // /opt/suricata/bin/suricata
	ConfigDir       string `yaml:"config_dir"`        // dir for generated suricata.yaml
	OutputDir       string `yaml:"output_dir"`        // dir for eve.json output (default: ConfigDir)
	RulePath        string `yaml:"rule_path"`         // directory containing suricata.rules
	Mode            string `yaml:"mode"`              // "af_packet" (default) or "pcap" (offline segments)
	Iface           string `yaml:"iface"`             // capture interface (af_packet mode)
	ClusterID       int    `yaml:"cluster_id"`        // AF_PACKET cluster-id (af_packet mode)
	RuleUpdateHours int    `yaml:"rule_update_hours"` // auto suricata-update interval (0=disable)
	HomeNet         string `yaml:"home_net"`          // HOME_NET override; empty = default RFC1918
	MaxRestarts     int    `yaml:"max_restarts"`      // max crash-restarts before giving up
	RuleIDOffset    uint64 `yaml:"rule_id_offset"`    // offset added to Suricata SID to avoid collision
	PcapDir         string // PCAP directory (set programmatically for pcap mode)
	IntervalSeconds int    `yaml:"interval_seconds"` // pcap mode poll interval (default 15)
	TapDevice       string `yaml:"tap_device"`       // TAP device name for mode=tap (default: nstap0)
}

// AlertSink is the interface the agent must provide for emitting alerts.
type AlertSink interface {
	PushAlert(a *model.Alert)
}

// CacheRing is the optional in-memory ring for dashboard visibility.
type CacheRing interface {
	Push(a *model.Alert)
}

// ─── Manager ────────────────────────────────────────────────────────────────

// Manager controls the Suricata subprocess lifecycle and eve ingestion.
type Manager struct {
	cfg   Config
	sink  AlertSink
	cache CacheRing // may be nil
	log   *slog.Logger

	cmd      *exec.Cmd
	mu       sync.Mutex
	cancel   context.CancelFunc
	restarts int

	// PostUpdateHook is called after suricata-update completes but before
	// Suricata reloads rules. Use this to merge additional rules.
	PostUpdateHook func()

	// stats (atomic)
	alertsIngested atomic.Int64
	alertsTotal    atomic.Int64
	running        atomic.Bool
	pid            atomic.Int32
	startTime      time.Time
	lastRuleUpdate time.Time
	rulesLoaded    atomic.Int32
	version        string
}

// NewManager creates a new Suricata manager. Does NOT start Suricata yet.
func NewManager(cfg Config, sink AlertSink, cache CacheRing, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	return &Manager{
		cfg:   cfg,
		sink:  sink,
		cache: cache,
		log:   log,
	}
}

// Start begins the Suricata subprocess and eve ingestion. Non-blocking.
func (m *Manager) Start(ctx context.Context) error {
	if !m.cfg.Enabled {
		m.log.Info("suricata: disabled")
		return nil
	}

	// Check binary exists
	binPath := m.cfg.BinPath
	if _, err := exec.LookPath(binPath); err != nil {
		m.log.Warn("suricata: binary not found, disabled", "path", binPath, "err", err)
		return fmt.Errorf("suricata binary not found: %s", binPath)
	}

	// Detect version
	if out, err := exec.Command(binPath, "-V").CombinedOutput(); err == nil {
		m.version = strings.TrimSpace(string(out))
	}

	// Ensure config dir
	if err := os.MkdirAll(m.cfg.ConfigDir, 0755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}

	// Generate suricata.yaml
	yamlPath := filepath.Join(m.cfg.ConfigDir, "suricata.yaml")
	if err := generateConfig(m.cfg, yamlPath); err != nil {
		return fmt.Errorf("generate suricata.yaml: %w", err)
	}

	ctx2, cancel := context.WithCancel(ctx)
	m.cancel = cancel

	mode := m.cfg.Mode
	if mode == "" {
		mode = "af_packet"
	}

	// In TAP mode, Suricata uses AF_PACKET on the TAP device created by
	// netsentry-capture. This gives full multi-threaded workers mode.
	if mode == "tap" {
		tapDev := m.cfg.TapDevice
		if tapDev == "" {
			tapDev = "nstap0"
		}
		m.cfg.Iface = tapDev
		mode = "af_packet" // reuse same runLoop
	}

	if mode == "pcap" {
		go m.runPcapLoop(ctx2, yamlPath)
	} else {
		go m.runLoop(ctx2, yamlPath)
	}

	// Schedule periodic rule updates
	if m.cfg.RuleUpdateHours > 0 {
		go m.ruleUpdateLoop(ctx2)
	}

	m.log.Info("suricata: started",
		"bin", binPath,
		"mode", mode,
		"iface", m.cfg.Iface,
		"cluster_id", m.cfg.ClusterID,
		"version", m.version,
	)
	return nil
}

// Stop gracefully shuts down Suricata.
func (m *Manager) Stop() {
	if m.cancel != nil {
		m.cancel()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cmd != nil && m.cmd.Process != nil {
		_ = m.cmd.Process.Signal(os.Interrupt) // SIGINT for graceful shutdown
		done := make(chan struct{})
		go func() {
			_ = m.cmd.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = m.cmd.Process.Kill()
		}
	}
	m.running.Store(false)
	m.pid.Store(0)
}

// ─── Process lifecycle ──────────────────────────────────────────────────────

func (m *Manager) runLoop(ctx context.Context, yamlPath string) {
	maxRestarts := m.cfg.MaxRestarts
	if maxRestarts <= 0 {
		maxRestarts = 5
	}

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		if m.restarts > maxRestarts {
			m.log.Error("suricata: max restarts exceeded, giving up", "restarts", m.restarts)
			return
		}

		err := m.runOnce(ctx, yamlPath)
		if ctx.Err() != nil {
			return // context cancelled = intentional stop
		}
		m.restarts++
		m.log.Warn("suricata: process exited, restarting",
			"err", err, "restart_count", m.restarts)
		time.Sleep(3 * time.Second) // back-off
	}
}

func (m *Manager) runOnce(ctx context.Context, yamlPath string) error {
	// eve.json goes to OutputDir (results/suricata/) if set, else ConfigDir
	eveDir := m.cfg.OutputDir
	if eveDir == "" {
		eveDir = m.cfg.ConfigDir
	}
	_ = os.MkdirAll(eveDir, 0755)
	evePath := filepath.Join(eveDir, "eve.json")
	// Remove stale eve.json so we don't re-ingest old alerts
	_ = os.Remove(evePath)

	m.mu.Lock()
	m.cmd = exec.CommandContext(ctx, m.cfg.BinPath,
		"-c", yamlPath,
		"--af-packet="+m.cfg.Iface,
		"--set", fmt.Sprintf("af-packet.0.cluster-id=%d", m.cfg.ClusterID),
		"--set", "af-packet.0.cluster-type=cluster_flow",
		"-l", eveDir,
	)
	m.cmd.Stdout = io.Discard
	m.cmd.Stderr = io.Discard
	m.mu.Unlock()

	if err := m.cmd.Start(); err != nil {
		return fmt.Errorf("start suricata: %w", err)
	}
	m.running.Store(true)
	m.pid.Store(int32(m.cmd.Process.Pid))
	m.startTime = time.Now()
	m.log.Info("suricata: process started", "pid", m.cmd.Process.Pid)

	// Start eve.json ingestion in parallel
	eveCtx, eveCancel := context.WithCancel(ctx)
	defer eveCancel()
	go m.tailEve(eveCtx, evePath)
	// Rotate eve.json hourly into YYYY-MM-DD/HH/ subdirectories
	go m.rotateEveLoop(eveCtx, evePath, eveDir)

	// Wait for process to exit
	err := m.cmd.Wait()
	m.running.Store(false)
	m.pid.Store(0)
	eveCancel()
	return err
}

// ─── PCAP offline mode ───────────────────────────────────────────────────────
// In pcap mode, Suricata processes sealed PCAP segments (like Zeek) instead of
// running a live AF_PACKET capture. This is required when capture uses AF_XDP
// because redirected packets don't reach the kernel AF_PACKET path.

func (m *Manager) runPcapLoop(ctx context.Context, yamlPath string) {
	interval := time.Duration(m.cfg.IntervalSeconds) * time.Second
	if interval <= 0 {
		interval = 15 * time.Second
	}

	m.running.Store(true)
	m.startTime = time.Now()
	m.log.Info("suricata: pcap mode started",
		"pcap_dir", m.cfg.PcapDir,
		"interval", interval,
	)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	defer m.running.Store(false)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.processPcapTick(ctx, yamlPath)
		}
	}
}

// processPcapTick finds unprocessed PCAP segments and runs Suricata on each.
func (m *Manager) processPcapTick(ctx context.Context, yamlPath string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	segments, err := m.findUnprocessedPcaps()
	if err != nil {
		m.log.Error("suricata: failed to find pcap segments", "err", err)
		return
	}
	if len(segments) == 0 {
		return
	}

	m.log.Info("suricata: processing pcap segments", "count", len(segments))
	for _, seg := range segments {
		select {
		case <-ctx.Done():
			return
		default:
		}

		if err := m.processPcapSegment(ctx, yamlPath, seg); err != nil {
			m.log.Error("suricata: segment processing failed",
				"segment", filepath.Base(seg), "err", err)
			continue
		}
		// Mark as processed
		_ = os.WriteFile(seg+".suricata-done",
			[]byte(time.Now().Format(time.RFC3339)), 0644)
	}
}

// findUnprocessedPcaps returns sealed PCAP files without a .suricata-done marker.
func (m *Manager) findUnprocessedPcaps() ([]string, error) {
	entries, err := os.ReadDir(m.cfg.PcapDir)
	if err != nil {
		return nil, err
	}

	var segments []string
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".pcap") {
			continue
		}
		full := filepath.Join(m.cfg.PcapDir, name)
		// Skip if already processed
		if _, err := os.Stat(full + ".suricata-done"); err == nil {
			continue
		}
		// Skip if still being written (active marker)
		if _, err := os.Stat(full + ".active"); err == nil {
			continue
		}
		segments = append(segments, full)
	}

	// Process in chronological order
	sort.Strings(segments)
	return segments, nil
}

// processPcapSegment runs Suricata on a single PCAP file and ingests alerts
// from the resulting eve.json.
func (m *Manager) processPcapSegment(ctx context.Context, yamlPath, pcapPath string) error {
	segName := strings.TrimSuffix(filepath.Base(pcapPath), ".pcap")
	eveDir := m.cfg.OutputDir
	if eveDir == "" {
		eveDir = m.cfg.ConfigDir
	}
	workDir := filepath.Join(eveDir, "pcap-work", segName)
	if err := os.MkdirAll(workDir, 0755); err != nil {
		return fmt.Errorf("create work dir: %w", err)
	}
	defer os.RemoveAll(workDir) // clean up after processing

	// Run: suricata -r <pcap> -c <yaml> -l <workdir>
	cmd := exec.CommandContext(ctx, m.cfg.BinPath,
		"-r", pcapPath,
		"-c", yamlPath,
		"-l", workDir,
	)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("suricata -r: %w", err)
	}

	// Parse the eve.json from the work directory
	evePath := filepath.Join(workDir, "eve.json")
	m.ingestEveFile(evePath)

	m.log.Debug("suricata: pcap segment done", "segment", segName)
	return nil
}

// ingestEveFile reads and processes all events from an eve.json file.
func (m *Manager) ingestEveFile(path string) {
	f, err := os.Open(path)
	if err != nil {
		return // no events produced for this segment
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 256*1024), 256*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) > 0 {
			m.processEveLine(line)
		}
	}
}

// ─── Eve.json tail + parse ──────────────────────────────────────────────────

func (m *Manager) tailEve(ctx context.Context, path string) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		m.tailOneEveFile(ctx, path)
	}
}

// tailOneEveFile opens eve.json at `path`, seeks to end, and tails until
// the file is rotated (renamed away) or the context is cancelled.
func (m *Manager) tailOneEveFile(ctx context.Context, path string) {
	// Wait for eve.json to appear (Suricata takes a moment to create it)
	var f *os.File
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
		var err error
		f, err = os.Open(path)
		if err == nil {
			break
		}
	}
	defer f.Close()

	// Seek to end — only process new alerts
	_, _ = f.Seek(0, io.SeekEnd)

	// Get initial inode to detect rotation
	origInfo, _ := f.Stat()
	idleCount := 0

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 256*1024), 256*1024)

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		if scanner.Scan() {
			line := scanner.Bytes()
			if len(line) == 0 {
				continue
			}
			m.processEveLine(line)
			idleCount = 0
		} else {
			// No more data — poll
			if err := scanner.Err(); err != nil {
				m.log.Warn("suricata: eve scanner error", "err", err)
				return
			}
			idleCount++
			// After 10 idle polls (~1s), check if the file was rotated
			if idleCount >= 10 && origInfo != nil {
				newInfo, err := os.Stat(path)
				if err != nil || !os.SameFile(origInfo, newInfo) {
					// File was renamed/rotated — drain remaining and reopen
					for scanner.Scan() {
						if line := scanner.Bytes(); len(line) > 0 {
							m.processEveLine(line)
						}
					}
					return // outer loop will reopen
				}
				idleCount = 0
			}
			time.Sleep(100 * time.Millisecond)
			// Reset scanner to pick up new data appended to file
			scanner = bufio.NewScanner(f)
			scanner.Buffer(make([]byte, 256*1024), 256*1024)
		}
	}
}

// rotateEveLoop runs alongside tailEve and archives the current eve.json
// into YYYY-MM-DD/HH/ subdirectories every hour. Uses rename+recreate: since
// tailEve holds the old fd it continues reading remaining data, then reopens
// the new file on next poll cycle.
func (m *Manager) rotateEveLoop(ctx context.Context, evePath, baseDir string) {
	// Wait for first hour boundary
	currentHour := time.Now().Format("2006-01-02/15")
	ticker := time.NewTicker(30 * time.Second) // check every 30s
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		nowHour := time.Now().Format("2006-01-02/15")
		if nowHour == currentHour {
			continue
		}
		// Hour changed — archive the current eve.json under the OLD hour
		archiveDir := filepath.Join(baseDir, currentHour)
		_ = os.MkdirAll(archiveDir, 0755)
		archivePath := filepath.Join(archiveDir, "eve.json")

		// Rename current → archive (Suricata keeps writing to old fd → gone file)
		if err := os.Rename(evePath, archivePath); err != nil {
			m.log.Warn("suricata: eve rotate rename failed", "err", err)
			currentHour = nowHour
			continue
		}
		m.log.Info("suricata: rotated eve.json", "archive", archivePath)
		currentHour = nowHour
	}
}

// eveEvent is the minimal structure we parse from eve.json.
type eveEvent struct {
	Timestamp string `json:"timestamp"`
	EventType string `json:"event_type"`
	SrcIP     string `json:"src_ip"`
	SrcPort   uint16 `json:"src_port"`
	DestIP    string `json:"dest_ip"`
	DestPort  uint16 `json:"dest_port"`
	Proto     string `json:"proto"`
	Alert     *struct {
		Action      string              `json:"action"`
		GID         int                 `json:"gid"`
		SignatureID uint64              `json:"signature_id"`
		Rev         int                 `json:"rev"`
		Signature   string              `json:"signature"`
		Category    string              `json:"category"`
		Severity    int                 `json:"severity"`
		Metadata    map[string][]string `json:"metadata"`
	} `json:"alert"`
	Stats *json.RawMessage `json:"stats"`
}

func (m *Manager) processEveLine(line []byte) {
	var evt eveEvent
	if err := json.Unmarshal(line, &evt); err != nil {
		return // skip malformed
	}

	m.alertsTotal.Add(1)

	if evt.EventType != "alert" || evt.Alert == nil {
		return
	}

	// Map severity: Suricata 1=highest → critical, 2=error, 3=warning, 4+=info
	level := "info"
	switch evt.Alert.Severity {
	case 1:
		level = "critical"
	case 2:
		level = "error"
	case 3:
		level = "warning"
	}

	ts, _ := time.Parse("2006-01-02T15:04:05.999999-0700", evt.Timestamp)
	if ts.IsZero() {
		ts = time.Now()
	}

	proto := strings.ToUpper(evt.Proto)

	details := fmt.Sprintf("sid=%d gid=%d rev=%d category=%s action=%s",
		evt.Alert.SignatureID, evt.Alert.GID, evt.Alert.Rev,
		evt.Alert.Category, evt.Alert.Action)

	alert := &model.Alert{
		Timestamp:  ts,
		RuleID:     m.cfg.RuleIDOffset + evt.Alert.SignatureID,
		RuleName:   "suricata." + evt.Alert.Signature,
		RuleType:   "suricata",
		AlertLevel: level,
		FiveTuple: model.FiveTuple{
			SrcIP:    evt.SrcIP,
			DstIP:    evt.DestIP,
			SrcPort:  evt.SrcPort,
			DstPort:  evt.DestPort,
			Protocol: proto,
		},
		Domain:  evt.Alert.Category,
		Details: details,
	}

	// Push to store (ClickHouse)
	m.sink.PushAlert(alert)
	// Push to in-memory cache (dashboard)
	if m.cache != nil {
		m.cache.Push(alert)
	}
	m.alertsIngested.Add(1)
}

// ─── Rule updates ───────────────────────────────────────────────────────────

func (m *Manager) ruleUpdateLoop(ctx context.Context) {
	interval := time.Duration(m.cfg.RuleUpdateHours) * time.Hour
	if interval <= 0 {
		return
	}

	// Run once at startup after a brief delay
	select {
	case <-ctx.Done():
		return
	case <-time.After(30 * time.Second):
	}
	m.updateRules()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.updateRules()
		}
	}
}

func (m *Manager) updateRules() {
	// Try suricata-update in the same prefix as the binary
	binDir := filepath.Dir(m.cfg.BinPath)
	updateBin := filepath.Join(binDir, "suricata-update")
	if _, err := os.Stat(updateBin); err != nil {
		// Fallback to system PATH
		updateBin = "suricata-update"
	}

	// Build suricata-update args. When RulePath is set, direct output there
	// instead of the default <prefix>/var/lib/suricata/rules.
	args := []string{"--suricata", m.cfg.BinPath}
	if m.cfg.RulePath != "" {
		_ = os.MkdirAll(m.cfg.RulePath, 0755)
		args = append(args, "--output", m.cfg.RulePath)
	}
	m.log.Info("suricata: updating rules", "updater", updateBin, "output", m.cfg.RulePath)

	cmd := exec.Command(updateBin, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		m.log.Warn("suricata: rule update failed", "err", err, "output", string(out))
		return
	}
	m.lastRuleUpdate = time.Now()
	m.log.Info("suricata: rules updated successfully")

	// Run post-update hook (e.g. merge DeepShield rules into suricata.rules)
	if m.PostUpdateHook != nil {
		m.PostUpdateHook()
	}

	// Signal Suricata to reload rules (SIGUSR2)
	m.mu.Lock()
	if m.cmd != nil && m.cmd.Process != nil {
		_ = m.cmd.Process.Signal(os.Signal(signalUSR2()))
		m.log.Info("suricata: sent SIGUSR2 for rule reload")
	}
	m.mu.Unlock()
}

// ─── Status API ─────────────────────────────────────────────────────────────

// Status returns the current Suricata status for the API.
type Status struct {
	Enabled        bool   `json:"enabled"`
	Running        bool   `json:"running"`
	Mode           string `json:"mode"`
	PID            int32  `json:"pid"`
	Version        string `json:"version"`
	UptimeSeconds  int64  `json:"uptime_seconds"`
	AlertsIngested int64  `json:"alerts_ingested"`
	EventsTotal    int64  `json:"events_total"`
	Restarts       int    `json:"restarts"`
	LastRuleUpdate string `json:"last_rule_update,omitempty"`
	BinPath        string `json:"bin_path"`
	Iface          string `json:"iface,omitempty"`
	ClusterID      int    `json:"cluster_id,omitempty"`
}

// GetStatus returns the current operational status.
func (m *Manager) GetStatus() Status {
	mode := m.cfg.Mode
	if mode == "" {
		mode = "af_packet"
	}
	s := Status{
		Enabled:        m.cfg.Enabled,
		Running:        m.running.Load(),
		Mode:           mode,
		PID:            m.pid.Load(),
		Version:        m.version,
		AlertsIngested: m.alertsIngested.Load(),
		EventsTotal:    m.alertsTotal.Load(),
		Restarts:       m.restarts,
		BinPath:        m.cfg.BinPath,
		Iface:          m.cfg.Iface,
		ClusterID:      m.cfg.ClusterID,
	}
	if s.Running && !m.startTime.IsZero() {
		s.UptimeSeconds = int64(time.Since(m.startTime).Seconds())
	}
	if !m.lastRuleUpdate.IsZero() {
		s.LastRuleUpdate = m.lastRuleUpdate.Format(time.RFC3339)
	}
	return s
}
