// Package uplink — config hot-update via long-poll.
//
// When the heartbeat response indicates ConfigChanged=true, the ConfigSync
// component fetches the updated config from the server and applies it at
// runtime without requiring an agent restart.
//
// The server endpoint is: GET /api/v1/agent/config?agent_id=N
// Response: JSON with config fields that can be hot-applied:
//   - alert_rules: array of alert rule definitions
//   - upload_policy: per-table upload mode (full/none/summary/sample)
//   - capture_filter: BPF filter string
//   - flowfeat_enabled: bool
//
// Fields not present in the response are left unchanged.
package uplink

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

// AgentConfig is the config payload received from the server.
type AgentConfig struct {
	AlertRules      []AlertRuleSpec   `json:"alert_rules,omitempty"`
	UploadPolicy    map[string]string `json:"upload_policy,omitempty"`
	CaptureFilter   string            `json:"capture_filter,omitempty"`
	FlowfeatEnabled *bool             `json:"flowfeat_enabled,omitempty"`
	Pricing         *PricingConfig    `json:"pricing,omitempty"`
	Version         int64             `json:"version,omitempty"`
}

// AlertRuleSpec defines an alert rule pushed from the server.
type AlertRuleSpec struct {
	ID             uint32  `json:"id"`
	Name           string  `json:"name"`
	RuleType       string  `json:"rule_type"`
	ConditionField string  `json:"condition_field"`
	ConditionOp    string  `json:"condition_operator"`
	ConditionValue string  `json:"condition_value"`
	AlertLevel     string  `json:"alert_level"`
	TargetProbes   []int64 `json:"target_probes,omitempty"`
	Enabled        bool    `json:"enabled"`
}

// ConfigSyncConfig holds parameters for the config sync component.
type ConfigSyncConfig struct {
	ServerURL   string
	APIKey      string
	PollTimeout time.Duration // timeout for the fetch request (default 10s)
}

// ConfigSync manages hot-updating agent config from the server.
// It is triggered by the heartbeat's ConfigChanged flag.
type ConfigSync struct {
	cfg         ConfigSyncConfig
	http        *http.Client
	mu          sync.Mutex
	version     int64 // last applied config version
	applied     int   // count of successful applies
	errors      int   // count of failed applies
	lastErr     string
	lastApplied time.Time

	// Callbacks for applying config sections (set by the agent main).
	OnAlertRules     func([]AlertRuleSpec) error
	OnUploadPolicy   func(map[string]string) error
	OnCaptureFilter  func(string) error
	OnFlowfeatToggle func(bool) error
	OnPricing        func(PricingConfig) error
}

// NewConfigSync creates a config sync component.
func NewConfigSync(cfg ConfigSyncConfig) *ConfigSync {
	if cfg.PollTimeout <= 0 {
		cfg.PollTimeout = 10 * time.Second
	}
	return &ConfigSync{
		cfg:  cfg,
		http: &http.Client{Timeout: cfg.PollTimeout},
	}
}

// FetchAndApply retrieves the latest config from the server and applies it.
// Called when the heartbeat reports ConfigChanged=true, or manually.
func (cs *ConfigSync) FetchAndApply(ctx context.Context, agentID uint32) error {
	cs.mu.Lock()
	defer cs.mu.Unlock()

	url := fmt.Sprintf("%s/api/v1/agent/config?agent_id=%d", cs.cfg.ServerURL, agentID)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return fmt.Errorf("config sync: new request: %w", err)
	}
	req.Header.Set("X-Api-Key", cs.cfg.APIKey)
	req.Header.Set("Accept", "application/json")

	resp, err := cs.http.Do(req)
	if err != nil {
		cs.errors++
		cs.lastErr = err.Error()
		return fmt.Errorf("config sync: http: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		// Server says config hasn't changed since our version.
		return nil
	}

	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		cs.errors++
		cs.lastErr = fmt.Sprintf("server returned %d: %s", resp.StatusCode, string(body))
		return fmt.Errorf("config sync: server returned %d", resp.StatusCode)
	}

	var cfg AgentConfig
	if err := json.NewDecoder(resp.Body).Decode(&cfg); err != nil {
		cs.errors++
		cs.lastErr = err.Error()
		return fmt.Errorf("config sync: decode: %w", err)
	}

	// Apply each section if present and callback is set.
	if cfg.AlertRules != nil && cs.OnAlertRules != nil {
		if err := cs.OnAlertRules(cfg.AlertRules); err != nil {
			slog.Warn("config sync: apply alert rules failed", "err", err)
		}
	}

	if cfg.UploadPolicy != nil && cs.OnUploadPolicy != nil {
		if err := cs.OnUploadPolicy(cfg.UploadPolicy); err != nil {
			slog.Warn("config sync: apply upload policy failed", "err", err)
		}
	}

	if cfg.CaptureFilter != "" && cs.OnCaptureFilter != nil {
		if err := cs.OnCaptureFilter(cfg.CaptureFilter); err != nil {
			slog.Warn("config sync: apply capture filter failed", "err", err)
		}
	}

	if cfg.FlowfeatEnabled != nil && cs.OnFlowfeatToggle != nil {
		if err := cs.OnFlowfeatToggle(*cfg.FlowfeatEnabled); err != nil {
			slog.Warn("config sync: apply flowfeat toggle failed", "err", err)
		}
	}

	if cfg.Pricing != nil && cfg.Pricing.Multiplier > 0 && cs.OnPricing != nil {
		if err := cs.OnPricing(*cfg.Pricing); err != nil {
			slog.Warn("config sync: apply pricing failed", "err", err)
		}
	}

	if cfg.Version > 0 {
		cs.version = cfg.Version
	}
	cs.applied++
	cs.lastApplied = time.Now()
	cs.lastErr = ""

	slog.Info("config sync: applied",
		"version", cfg.Version,
		"alert_rules", len(cfg.AlertRules),
		"upload_policy_keys", len(cfg.UploadPolicy),
		"capture_filter", cfg.CaptureFilter != "",
		"flowfeat", cfg.FlowfeatEnabled != nil,
	)

	return nil
}

// Status returns the current config sync status.
type ConfigSyncStatus struct {
	Version     int64     `json:"version"`
	Applied     int       `json:"applied"`
	Errors      int       `json:"errors"`
	LastApplied time.Time `json:"last_applied,omitempty"`
	LastError   string    `json:"last_error,omitempty"`
}

func (cs *ConfigSync) Status() ConfigSyncStatus {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return ConfigSyncStatus{
		Version:     cs.version,
		Applied:     cs.applied,
		Errors:      cs.errors,
		LastApplied: cs.lastApplied,
		LastError:   cs.lastErr,
	}
}

// PushConfig sends a config update to the server (for agent-initiated config
// changes that should be persisted server-side).
func (cs *ConfigSync) PushConfig(ctx context.Context, agentID uint32, cfg *AgentConfig) error {
	url := fmt.Sprintf("%s/api/v1/agent/config?agent_id=%d", cs.cfg.ServerURL, agentID)

	body, _ := json.Marshal(cfg)
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("push config: new request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Api-Key", cs.cfg.APIKey)

	resp, err := cs.http.Do(req)
	if err != nil {
		return fmt.Errorf("push config: http: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("push config: server returned %d: %s", resp.StatusCode, string(respBody))
	}

	return nil
}
