package uplink

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"netsentry/probe/agent/internal/feature"
	"netsentry/probe/agent/internal/store"
	"netsentry/probe/agent/pkg/model"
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
	batcher    *Batcher
	heartbeat  *Heartbeat
	client     *Client
	aggregator *Aggregator
	profiler   *feature.ProfileAggregator
	flowAgg    *store.FlowAggregator

	// Cancel function for the uplink goroutines
	cancel context.CancelFunc

	// State
	probeID   string
	connected bool

	// Upload policy
	policy PolicyConfig

	// Last heartbeat time
	lastHeartbeat      time.Time
	lastHeartbeatError string

	// Config persistence
	statePath string

	// WAL directory for durable retry on flush failure
	walDir string

	// Config sync for hot-update from server
	configSync *ConfigSync

	// Pricing callback (stored for reconnect)
	onPricing func(PricingConfig)
}

// UplinkStatus is the JSON response for GET /api/uplink/status.
type UplinkStatus struct {
	Connected          bool              `json:"connected"`
	Enabled            bool              `json:"enabled"`
	ServerURL          string            `json:"server_url"`
	APIKeyMasked       string            `json:"api_key_masked"`
	AgentID            uint32            `json:"agent_id"`
	ProbeID            string            `json:"probe_id"`
	OrgID              uint16            `json:"org_id"`
	SentBatches        uint64            `json:"sent_batches"`
	FailedBatches      uint64            `json:"failed_batches"`
	LastHeartbeat      string            `json:"last_heartbeat,omitempty"`
	HeartbeatError     string            `json:"heartbeat_error,omitempty"`
	HeartbeatIntervalS int               `json:"heartbeat_interval_s"`
	BatchRows          int               `json:"batch_rows"`
	FlushIntervalS     int               `json:"flush_interval_s"`
	Gzip               bool              `json:"gzip"`
	Error              string            `json:"error,omitempty"`
	UploadPolicy       map[string]string `json:"upload_policy,omitempty"`
	AggregatorBuckets  int               `json:"aggregator_buckets,omitempty"`
	AggregatorWindowS  int               `json:"aggregator_window_s,omitempty"`
	TotalBytesSent     uint64            `json:"total_bytes_sent,omitempty"`
	TableStats         []TableStat       `json:"table_stats,omitempty"`

	// WAL (Write-Ahead Log) stats for durable retry
	WALEntries   int    `json:"wal_entries,omitempty"`
	WALSizeBytes int64  `json:"wal_size_bytes,omitempty"`
	RowsDropped  uint64 `json:"rows_dropped,omitempty"`
}

// ConnectRequest is the JSON body for POST /api/uplink/connect.
type ConnectRequest struct {
	ServerURL          string            `json:"server_url"`
	APIKey             string            `json:"api_key"`
	OrgID              uint16            `json:"org_id"`
	BatchRows          int               `json:"batch_rows"`
	FlushIntervalS     int               `json:"flush_interval_s"`
	HeartbeatIntervalS int               `json:"heartbeat_interval_s"`
	Gzip               *bool             `json:"gzip"`
	UploadPolicy       map[string]string `json:"upload_policy,omitempty"`
	SummaryWindowS     int               `json:"summary_window_s,omitempty"`
}

// NewManager creates a new uplink manager. The localStore is the
// unwrapped store that will be used when uplink is disconnected.
func NewManager(localStore store.Store, probeID, statePath, walDir string) *Manager {
	// Wrap local store with flow aggregation even without uplink,
	// so session_flows volume is reduced ~25x regardless of connection state.
	flowAgg := store.NewFlowAggregator(localStore, 30*time.Second)
	wrapped := &flowAggStore{inner: localStore, flowAgg: flowAgg}
	var s store.Store = wrapped
	m := &Manager{
		localStore: localStore,
		probeID:    probeID,
		statePath:  statePath,
		walDir:     walDir,
		flowAgg:    flowAgg,
	}
	m.current.Store(&s)
	return m
}

// StartFlowAgg starts the flow aggregator's periodic flush goroutine.
// Called once at agent startup; the goroutine runs until the aggregator's
// context is cancelled (on Disconnect or Close).
func (m *Manager) StartFlowAgg(ctx context.Context) {
	if m.flowAgg != nil {
		go m.flowAgg.Run(ctx)
	}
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

// SetConfigSync attaches a ConfigSync that will be wired to the heartbeat
// on the next Connect call, enabling hot config updates from the server.
func (m *Manager) SetConfigSync(cs *ConfigSync) {
	m.mu.Lock()
	m.configSync = cs
	m.mu.Unlock()
}

// ── Manager implements store.Store via indirection through the atomic pointer.
// This allows the pipeline to hold a reference to the Manager itself, and
// hot-swap the underlying store when connect/disconnect happens at runtime.

func (m *Manager) store() store.Store { return m.Store() }

func (m *Manager) PushDNS(s *model.Session)            { m.store().PushDNS(s) }
func (m *Manager) PushHTTP(s *model.Session)           { m.store().PushHTTP(s) }
func (m *Manager) PushTLS(s *model.Session)            { m.store().PushTLS(s) }
func (m *Manager) PushICMP(s *model.Session)           { m.store().PushICMP(s) }
func (m *Manager) PushFlow(f *model.Flow)              { m.store().PushFlow(f) }
func (m *Manager) PushL2Frame(f *model.Flow)           { m.store().PushL2Frame(f) }
func (m *Manager) PushAlert(a *model.Alert)            { m.store().PushAlert(a) }
func (m *Manager) PushDNSTx(t *model.DNSTransaction)   { m.store().PushDNSTx(t) }
func (m *Manager) PushHTTPTx(t *model.HTTPTransaction) { m.store().PushHTTPTx(t) }
func (m *Manager) PushSegment(s *model.PcapSegment)    { m.store().PushSegment(s) }
func (m *Manager) PushSSH(s *model.Session)            { m.store().PushSSH(s) }
func (m *Manager) PushSyslog(s *model.Session)         { m.store().PushSyslog(s) }
func (m *Manager) PushNetBIOS(s *model.Session)        { m.store().PushNetBIOS(s) }
func (m *Manager) Stats() *store.Stats                 { return m.store().Stats() }
func (m *Manager) Close(ctx context.Context) error     { return m.store().Close(ctx) }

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

	walDir := m.walDir
	if walDir == "" {
		walDir = "/var/lib/netsentry/wal"
	}
	batcher := NewBatcher(client, req.BatchRows,
		time.Duration(req.FlushIntervalS)*time.Second, walDir)

	heartbeat := NewHeartbeat(HeartbeatConfig{
		ServerURL: req.ServerURL,
		APIKey:    req.APIKey,
		ProbeID:   m.probeID,
		Interval:  time.Duration(req.HeartbeatIntervalS) * time.Second,
	}, client)

	// Wire config sync if available (set externally via SetConfigSync).
	// Note: Connect already holds m.mu, so no additional lock needed.
	if m.configSync != nil {
		heartbeat.SetConfigSync(m.configSync)
	}
	// Wire pricing callback if set.
	if m.onPricing != nil {
		heartbeat.OnPricing = m.onPricing
	}
	// Signal batcher after registration so WAL replay uses valid agent_id.
	heartbeat.OnRegistered = batcher.NotifyRegistered

	// Build upload policy
	policy := DefaultPolicy()
	if req.UploadPolicy != nil {
		for table, mode := range req.UploadPolicy {
			policy[table] = ParsePolicy(mode)
		}
	}
	m.policy = policy

	// Build aggregator for summary-mode tables
	summaryWindow := 5 * time.Minute
	if req.SummaryWindowS > 0 {
		summaryWindow = time.Duration(req.SummaryWindowS) * time.Second
	}
	aggregator := NewAggregator(summaryWindow, batcher)

	// Profile aggregator: emits host_profiles and domain_profiles
	profiler := feature.NewProfileAggregator(summaryWindow, func(table string, row map[string]any) {
		batcher.Push(table, row)
	})

	// Wrap store with TeeStore
	tee := NewTeeStore(m.localStore, batcher, m.probeID, policy, aggregator, profiler)

	// Flow aggregator: batches per-flow_hash snapshots and flushes
	// one aggregated row every 30s, reducing session_flows volume ~25x.
	flowAgg := store.NewFlowAggregator(&flowDirectStore{tee: tee}, 30*time.Second)
	tee.SetFlowAggregator(flowAgg)

	var s store.Store = tee
	m.current.Store(&s)

	// Start goroutines
	ctx, cancel := context.WithCancel(context.Background())
	go batcher.Run(ctx)
	go heartbeat.Run(ctx)
	go aggregator.Run(ctx)
	go profiler.Run(ctx)
	go flowAgg.Run(ctx)
	go m.heartbeatWatcher(ctx, heartbeat)

	m.client = client
	m.batcher = batcher
	m.heartbeat = heartbeat
	m.aggregator = aggregator
	m.profiler = profiler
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

	// Restore flow-aggregated local store
	flowAgg := store.NewFlowAggregator(m.localStore, 30*time.Second)
	wrapped := &flowAggStore{inner: m.localStore, flowAgg: flowAgg}
	var s store.Store = wrapped
	m.current.Store(&s)
	m.flowAgg = flowAgg
	go flowAgg.Run(context.Background())

	m.client = nil
	m.batcher = nil
	m.heartbeat = nil
	m.aggregator = nil
	m.profiler = nil
	m.cancel = nil
	m.connected = false

	// Clear persisted state
	m.clearState()

	slog.Info("uplink: disconnected via manager")
	return nil
}

// Status returns the current uplink status for the dashboard.
// Client returns the underlying uplink client (nil when disconnected).
// Used by the intel enricher to query the server's threat intel API.
func (m *Manager) Client() *Client {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.client
}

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
		st.TotalBytesSent = m.client.TotalBytesSent()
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
	st.HeartbeatError = m.lastHeartbeatError

	// Upload policy
	if m.policy != nil {
		policyMap := make(map[string]string)
		for table, p := range m.policy {
			switch p.Mode {
			case UploadFull:
				policyMap[table] = "full"
			case UploadNone:
				policyMap[table] = "none"
			case UploadSummary:
				policyMap[table] = "summary"
			case UploadSample:
				policyMap[table] = "sample"
			}
		}
		st.UploadPolicy = policyMap
	}

	// Aggregator stats
	if m.aggregator != nil {
		buckets, _ := m.aggregator.Stats()
		st.AggregatorBuckets = buckets
		st.AggregatorWindowS = int(m.aggregator.window.Seconds())
	}

	// Per-table stats
	if m.batcher != nil {
		st.TableStats = m.batcher.TableStats()
		st.RowsDropped = m.batcher.rowsDropped.Load()
		if m.batcher.wal != nil {
			st.WALEntries = m.batcher.wal.Count()
			st.WALSizeBytes = m.batcher.wal.Size()
		}
	}

	return st
}

// LLMEndpoint returns the server-pushed LLM proxy URL from the last heartbeat,
// or empty string if uplink is not connected or no endpoint was pushed.
func (m *Manager) LLMEndpoint() string {
	m.mu.Lock()
	hb := m.heartbeat
	m.mu.Unlock()
	if hb == nil {
		return ""
	}
	return hb.LLMEndpoint()
}

// SetOnPricing registers a callback that fires when the server pushes pricing
// config via heartbeat. The callback is forwarded to the active Heartbeat (and
// future ones on reconnect).
func (m *Manager) SetOnPricing(fn func(PricingConfig)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.heartbeat != nil {
		m.heartbeat.OnPricing = fn
	}
	// Store for future heartbeats on reconnect
	m.onPricing = fn
}

// FetchPricing makes an on-demand HTTP GET to the server's /api/v1/pricing
// endpoint and returns the current pricing. This allows the agent to serve
// fresh pricing on dashboard page refresh without waiting for the next heartbeat.
func (m *Manager) FetchPricing() (*PricingConfig, error) {
	m.mu.Lock()
	client := m.client
	m.mu.Unlock()
	if client == nil {
		return nil, fmt.Errorf("not connected")
	}

	url := client.cfg.ServerURL + "/api/v1/pricing"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Api-Key", client.cfg.APIKey)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("server returned %d", resp.StatusCode)
	}

	var result struct {
		Multiplier       int     `json:"multiplier"`
		BaseInputPerM    float64 `json:"base_input_per_m"`
		BaseOutputPerM   float64 `json:"base_output_per_m"`
		BaseCacheHitPerM float64 `json:"base_cache_hit_per_m"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	return &PricingConfig{
		Multiplier:       result.Multiplier,
		BaseInputPerM:    result.BaseInputPerM,
		BaseOutputPerM:   result.BaseOutputPerM,
		BaseCacheHitPerM: result.BaseCacheHitPerM,
	}, nil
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
			// Read the actual last successful heartbeat time from the
			// Heartbeat struct, which is only updated when sendHeartbeat()
			// gets a 2xx response.
			last := hb.LastSuccess()
			m.mu.Lock()
			if !last.IsZero() {
				m.lastHeartbeat = last
			}
			m.lastHeartbeatError = hb.LastError()
			m.mu.Unlock()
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
		"upload_policy":        req.UploadPolicy,
		"summary_window_s":     req.SummaryWindowS,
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
		SummaryWindowS:     intVal(raw, "summary_window_s"),
	}
	if v, ok := raw["gzip"].(bool); ok {
		req.Gzip = &v
	}
	if policyRaw, ok := raw["upload_policy"].(map[string]any); ok {
		req.UploadPolicy = make(map[string]string)
		for k, v := range policyRaw {
			if s, ok := v.(string); ok {
				req.UploadPolicy[k] = s
			}
		}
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

// flowAggStore wraps a store.Store so that PushFlow routes through a
// FlowAggregator while all other methods delegate directly to the inner
// store. Used when uplink is disconnected to still get flow aggregation.
type flowAggStore struct {
	inner   store.Store
	flowAgg *store.FlowAggregator
}

func (f *flowAggStore) PushDNS(s *model.Session)             { f.inner.PushDNS(s) }
func (f *flowAggStore) PushHTTP(s *model.Session)            { f.inner.PushHTTP(s) }
func (f *flowAggStore) PushTLS(s *model.Session)             { f.inner.PushTLS(s) }
func (f *flowAggStore) PushICMP(s *model.Session)            { f.inner.PushICMP(s) }
func (f *flowAggStore) PushFlow(fl *model.Flow)              { f.flowAgg.Push(fl) }
func (f *flowAggStore) PushL2Frame(fl *model.Flow)           { f.inner.PushL2Frame(fl) }
func (f *flowAggStore) PushAlert(a *model.Alert)             { f.inner.PushAlert(a) }
func (f *flowAggStore) PushDNSTx(tx *model.DNSTransaction)   { f.inner.PushDNSTx(tx) }
func (f *flowAggStore) PushHTTPTx(tx *model.HTTPTransaction) { f.inner.PushHTTPTx(tx) }
func (f *flowAggStore) PushSegment(s *model.PcapSegment)     { f.inner.PushSegment(s) }
func (f *flowAggStore) PushSSH(s *model.Session)             { f.inner.PushSSH(s) }
func (f *flowAggStore) PushSyslog(s *model.Session)          { f.inner.PushSyslog(s) }
func (f *flowAggStore) PushNetBIOS(s *model.Session)         { f.inner.PushNetBIOS(s) }
func (f *flowAggStore) Stats() *store.Stats                  { return f.inner.Stats() }
func (f *flowAggStore) Close(ctx context.Context) error      { return f.inner.Close(ctx) }
