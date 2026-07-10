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
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"netsentry/probe/agent/pkg/model"
)

// ─── Configuration ──────────────────────────────────────────────────────────

// Config holds Suricata integration settings from agent.yaml / config.yaml.
type Config struct {
	Enabled          bool   `yaml:"enabled"`
	BinPath          string `yaml:"bin_path"`           // /opt/suricata/bin/suricata
	ConfigDir        string `yaml:"config_dir"`         // dir for generated suricata.yaml + eve output
	Iface            string `yaml:"iface"`              // capture interface (same as NetSentry)
	ClusterID        int    `yaml:"cluster_id"`         // AF_PACKET cluster-id (must differ from capture fanout_id)
	RuleUpdateHours  int    `yaml:"rule_update_hours"`  // auto suricata-update interval (0=disable)
	HomeNet          string `yaml:"home_net"`           // HOME_NET override; empty = default RFC1918
	MaxRestarts      int    `yaml:"max_restarts"`       // max crash-restarts before giving up
	RuleIDOffset     uint64 `yaml:"rule_id_offset"`     // offset added to Suricata SID to avoid collision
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
	cfg      Config
	sink     AlertSink
	cache    CacheRing // may be nil
	log      *slog.Logger

	cmd      *exec.Cmd
	mu       sync.Mutex
	cancel   context.CancelFunc
	restarts int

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

	go m.runLoop(ctx2, yamlPath)

	// Schedule periodic rule updates
	if m.cfg.RuleUpdateHours > 0 {
		go m.ruleUpdateLoop(ctx2)
	}

	m.log.Info("suricata: started",
		"bin", binPath,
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
	evePath := filepath.Join(m.cfg.ConfigDir, "eve.json")
	// Remove stale eve.json so we don't re-ingest old alerts
	_ = os.Remove(evePath)

	m.mu.Lock()
	m.cmd = exec.CommandContext(ctx, m.cfg.BinPath,
		"-c", yamlPath,
		"--af-packet="+m.cfg.Iface,
		"--set", fmt.Sprintf("af-packet.0.cluster-id=%d", m.cfg.ClusterID),
		"--set", "af-packet.0.cluster-type=cluster_flow",
		"-l", m.cfg.ConfigDir,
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

	// Wait for process to exit
	err := m.cmd.Wait()
	m.running.Store(false)
	m.pid.Store(0)
	eveCancel()
	return err
}

// ─── Eve.json tail + parse ──────────────────────────────────────────────────

func (m *Manager) tailEve(ctx context.Context, path string) {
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
		} else {
			// No more data — poll
			if err := scanner.Err(); err != nil {
				m.log.Warn("suricata: eve scanner error", "err", err)
				return
			}
			time.Sleep(100 * time.Millisecond)
			// Reset scanner to pick up new data appended to file
			scanner = bufio.NewScanner(f)
			scanner.Buffer(make([]byte, 256*1024), 256*1024)
		}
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
		Action      string `json:"action"`
		GID         int    `json:"gid"`
		SignatureID uint64 `json:"signature_id"`
		Rev         int    `json:"rev"`
		Signature   string `json:"signature"`
		Category    string `json:"category"`
		Severity    int    `json:"severity"`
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

	m.log.Info("suricata: updating rules", "updater", updateBin)

	cmd := exec.Command(updateBin, "--suricata", m.cfg.BinPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		m.log.Warn("suricata: rule update failed", "err", err, "output", string(out))
		return
	}
	m.lastRuleUpdate = time.Now()
	m.log.Info("suricata: rules updated successfully")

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
	PID            int32  `json:"pid"`
	Version        string `json:"version"`
	UptimeSeconds  int64  `json:"uptime_seconds"`
	AlertsIngested int64  `json:"alerts_ingested"`
	EventsTotal    int64  `json:"events_total"`
	Restarts       int    `json:"restarts"`
	LastRuleUpdate string `json:"last_rule_update,omitempty"`
	BinPath        string `json:"bin_path"`
	Iface          string `json:"iface"`
	ClusterID      int    `json:"cluster_id"`
}

// GetStatus returns the current operational status.
func (m *Manager) GetStatus() Status {
	s := Status{
		Enabled:        m.cfg.Enabled,
		Running:        m.running.Load(),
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
