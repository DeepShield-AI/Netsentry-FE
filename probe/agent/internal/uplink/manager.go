package uplink

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"siteguard/probe/agent/internal/store"
	_ "siteguard/probe/agent/pkg/model"
)

// Manager provides runtime control over the uplink subsystem.
// It supports hot-connect/disconnect without agent restart, and
// exposes status for the dashboard.
type Manager struct {
	mu sync.Mutex

	// localStore is the original (unwrapped) store — always non-nil.
	localStore store.Store

	// currentStore is what the pipeline sees; may be localStore or TeeStore.
	current atomic.Pointer[store.Store]

	// Active uplink components (nil when disconnected)
	batcher   *Batcher
	heartbeat *Heartbeat
	client    *Client

	// Cancel function for the uplink goroutines
	cancel context.CancelFunc

	// State
	probeID   string
	connected bool

	// Last heartbeat time
	lastHeartbeat time.Time

	// Config persistence
	statePath string
}

// UplinkStatus is the JSON response for GET /api/uplink/status.
type UplinkStatus struct {
	Connected          bool   `json:"connected"`
	Enabled            bool   `json:"enabled"`
	ServerURL          string `json:"server_url"`
	APIKeyMasked       string `json:"api_key_masked"`
	AgentID            uint32 `json:"agent_id"`
	ProbeID            string `json:"probe_id"`
	OrgID              uint16 `json:"org_id"`
	SentBatches        uint64 `json:"sent_batches"`
	FailedBatches      uint64 `json:"failed_batches"`
	LastHeartbeat      string `json:"last_heartbeat,omitempty"`
	HeartbeatIntervalS int    `json:"heartbeat_interval_s"`
	BatchRows          int    `json:"batch_rows"`
	FlushIntervalS     int    `json:"flush_interval_s"`
	Gzip               bool   `json:"gzip"`
	Error              string `json:"error,omitempty"`
}

// ConnectRequest is the JSON body for POST /api/uplink/connect.
type ConnectRequest struct {
	ServerURL          string `json:"server_url"`
	APIKey             string `json:"api_key"`
	OrgID              uint16 `json:"org_id"`
	BatchRows          int    `json:"batch_rows"`
	FlushIntervalS     int    `json:"flush_interval_s"`
	HeartbeatIntervalS int    `json:"heartbeat_interval_s"`
	Gzip               *bool  `json:"gzip"`
}

// NewManager creates a new uplink manager. The localStore is the
// unwrapped store that will be used when uplink is disconnected.
func NewManager(localStore store.Store, probeID, statePath string) *Manager {
	m := &Manager{
		localStore: localStore,
		probeID:    probeID,
		statePath:  statePath,
	}
	var s store.Store = localStore
	m.current.Store(&s)
	return m
}

// Store returns the current store.Store (either local or TeeStore).
// Use this to get the store that the pipeline should push to.
func (m *Manager) Store() store.Store {
	ptr := m.current.Load()
	if ptr == nil {
		return m.localStore
	}
	return *ptr
}

// Connect establishes the uplink: creates client, batcher, heartbeat,
// wraps the store with TeeStore, and starts goroutines.
func (m *Manager) Connect(req ConnectRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.connected {
		return ErrAlreadyConnected
	}

	if req.ServerURL == "" || req.APIKey == "" {
		return ErrMissingConfig
	}

	// Apply defaults
	if req.OrgID == 0 {
		req.OrgID = 1
	}
	if req.BatchRows <= 0 {
		req.BatchRows = 500
	}
	if req.FlushIntervalS <= 0 {
		req.FlushIntervalS = 5
	}
	if req.HeartbeatIntervalS <= 0 {
		req.HeartbeatIntervalS = 30
	}
	gzip := true
	if req.Gzip != nil {
		gzip = *req.Gzip
	}

	client := NewClient(Config{
		ServerURL:     req.ServerURL,
		APIKey:        req.APIKey,
		OrgID:         req.OrgID,
		ProbeID:       m.probeID,
		BatchRows:     req.BatchRows,
		FlushInterval: time.Duration(req.FlushIntervalS) * time.Second,
		Timeout:       10 * time.Second,
		Gzip:          gzip,
	})

	batcher := NewBatcher(client, req.BatchRows,
		time.Duration(req.FlushIntervalS)*time.Second)

	heartbeat := NewHeartbeat(HeartbeatConfig{
		ServerURL: req.ServerURL,
		APIKey:    req.APIKey,
		ProbeID:   m.probeID,
		Interval:  time.Duration(req.HeartbeatIntervalS) * time.Second,
	}, client)

	// Wrap store with TeeStore
	tee := NewTeeStore(m.localStore, batcher, m.probeID)
	var s store.Store = tee
	m.current.Store(&s)

	// Start goroutines
	ctx, cancel := context.WithCancel(context.Background())
	go batcher.Run(ctx)
	go heartbeat.Run(ctx)
	go m.heartbeatWatcher(ctx, heartbeat)

	m.client = client
	m.batcher = batcher
	m.heartbeat = heartbeat
	m.cancel = cancel
	m.connected = true

	// Persist state
	m.saveState(req)

	slog.Info("uplink: connected via manager",
		"server", req.ServerURL, "probe_id", m.probeID)
	return nil
}

// Disconnect tears down the uplink: cancels goroutines, flushes batcher,
// restores the original store.
func (m *Manager) Disconnect() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.connected {
		return ErrNotConnected
	}

	// Cancel goroutines
	if m.cancel != nil {
		m.cancel()
	}

	// Flush remaining data
	if m.batcher != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = m.batcher.Close(ctx)
		cancel()
	}

	// Restore original store
	var s store.Store = m.localStore
	m.current.Store(&s)

	m.client = nil
	m.batcher = nil
	m.heartbeat = nil
	m.cancel = nil
	m.connected = false

	// Clear persisted state
	m.clearState()

	slog.Info("uplink: disconnected via manager")
	return nil
}

// Status returns the current uplink status for the dashboard.
func (m *Manager) Status() UplinkStatus {
	m.mu.Lock()
	defer m.mu.Unlock()

	st := UplinkStatus{
		Connected: m.connected,
		Enabled:   m.connected,
		ProbeID:   m.probeID,
	}

	if m.client != nil {
		cfg := m.client.cfg
		st.ServerURL = cfg.ServerURL
		st.APIKeyMasked = maskKey(cfg.APIKey)
		st.AgentID = cfg.AgentID
		st.OrgID = cfg.OrgID
		st.SentBatches = m.client.Sent()
		st.FailedBatches = m.client.Failed()
		st.BatchRows = cfg.BatchRows
		st.FlushIntervalS = int(cfg.FlushInterval.Seconds())
		st.Gzip = cfg.Gzip
	}

	if m.heartbeat != nil {
		st.HeartbeatIntervalS = int(m.heartbeat.cfg.Interval.Seconds())
		st.AgentID = m.heartbeat.AgentID()
	}

	if !m.lastHeartbeat.IsZero() {
		st.LastHeartbeat = m.lastHeartbeat.Format(time.RFC3339)
	}

	return st
}

// heartbeatWatcher monitors the heartbeat goroutine and records last success.
func (m *Manager) heartbeatWatcher(ctx context.Context, hb *Heartbeat) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if hb.AgentID() > 0 {
				m.mu.Lock()
				m.lastHeartbeat = time.Now()
				m.mu.Unlock()
			}
		}
	}
}

// saveState persists the uplink config so it survives agent restarts.
func (m *Manager) saveState(req ConnectRequest) {
	if m.statePath == "" {
		return
	}
	dir := filepath.Dir(m.statePath)
	_ = os.MkdirAll(dir, 0755)

	gzip := true
	if req.Gzip != nil {
		gzip = *req.Gzip
	}

	data, _ := json.MarshalIndent(map[string]any{
		"server_url":           req.ServerURL,
		"api_key":              req.APIKey,
		"org_id":               req.OrgID,
		"batch_rows":           req.BatchRows,
		"flush_interval_s":     req.FlushIntervalS,
		"heartbeat_interval_s": req.HeartbeatIntervalS,
		"gzip":                 gzip,
	}, "", "  ")
	_ = os.WriteFile(m.statePath, data, 0600)
}

// clearState removes the persisted uplink state.
func (m *Manager) clearState() {
	if m.statePath != "" {
		_ = os.Remove(m.statePath)
	}
}

// LoadState reads persisted uplink config and auto-connects if found.
func (m *Manager) LoadState() error {
	if m.statePath == "" {
		return nil
	}
	data, err := os.ReadFile(m.statePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	req := ConnectRequest{
		ServerURL:          strVal(raw, "server_url"),
		APIKey:             strVal(raw, "api_key"),
		OrgID:              uint16(intVal(raw, "org_id")),
		BatchRows:          intVal(raw, "batch_rows"),
		FlushIntervalS:     intVal(raw, "flush_interval_s"),
		HeartbeatIntervalS: intVal(raw, "heartbeat_interval_s"),
	}
	if v, ok := raw["gzip"].(bool); ok {
		req.Gzip = &v
	}

	if req.ServerURL == "" || req.APIKey == "" {
		return nil
	}

	slog.Info("uplink: auto-connecting from saved state", "server", req.ServerURL)
	return m.Connect(req)
}

func maskKey(key string) string {
	if len(key) <= 8 {
		return "****"
	}
	return key[:4] + "****" + key[len(key)-3:]
}

func strVal(m map[string]any, k string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

func intVal(m map[string]any, k string) int {
	if v, ok := m[k].(float64); ok {
		return int(v)
	}
	return 0
}
